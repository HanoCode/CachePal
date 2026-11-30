// Package scan measures what a registry's rules would clean. It produces a
// Plan of Candidates with real measured sizes, filtered by the safety policy,
// for display and user confirmation. Scan never deletes; it only measures.
//
// Measurement walks each rule's paths, expands "~", skips symlinks (per the
// safety policy), and enforces protected paths. Generic cache roots produce a
// single candidate per root when they exceed their MinMB threshold.
package scan

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"

	"github.com/HanoCode/CachePal/internal/core/rule"
	"github.com/HanoCode/CachePal/internal/core/safety"
)

// Scanner measures cleanup candidates from a registry.
type Scanner struct {
	reg    *rule.Registry
	policy *safety.Policy
	// home is the user's home directory. It is injected (rather than resolved
	// here) so "~" expansion has a single source of truth shared with the
	// safety policy, and so tests can point it at a temp tree.
	home string
}

// New returns a Scanner for reg, guarded by policy, expanding "~" against home.
func New(reg *rule.Registry, policy *safety.Policy, home string) *Scanner {
	return &Scanner{reg: reg, policy: policy, home: home}
}

// Scan measures all rules applicable to the current platform and returns a
// Plan sorted by size (largest first). It honours ctx cancellation so a UI can
// abort a long scan. Rules whose paths are protected, or that are below their
// MinMB threshold, are omitted entirely.
func (s *Scanner) Scan(ctx context.Context) (*Plan, error) {
	goos := runtime.GOOS
	home := s.home

	applicable := make([]*rule.Rule, 0, len(s.reg.Rules))
	for i := range s.reg.Rules {
		if s.reg.Rules[i].AppliesToPlatform(goos) {
			applicable = append(applicable, &s.reg.Rules[i])
		}
	}

	// Measure rules in parallel; each rule's measurement is independent.
	results := make([]Candidate, len(applicable))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8) // bound concurrency for many rules

	for i, r := range applicable {
		wg.Add(1)
		go func(idx int, ru *rule.Rule) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			cand, ok := s.measureRule(ctx, ru, home)
			if !ok {
				results[idx] = Candidate{} // omitted; filtered below
				return
			}
			results[idx] = cand
		}(i, r)
	}
	wg.Wait()

	// Collect paths already claimed by a specific rule so a generic cache root
	// does not double-count the same bytes. A generic root (e.g. ~/Library/Caches)
	// may surface a parent dir whose subtree an explicit rule already pointed at
	// (or vice-versa), so the check must be prefix-aware, not exact-match.
	var claimed []string
	for _, c := range results {
		claimed = append(claimed, c.Paths...)
	}

	// Add generic cache roots that exceed their threshold, counting only paths
	// not already covered (ancestor or descendant) by an explicit rule.
	for _, g := range s.reg.Generic {
		cand, ok := s.measureGeneric(ctx, g, home)
		if !ok {
			continue
		}
		var fresh []string
		var total int64
		var count int
		for _, p := range cand.Paths {
			if overlapsAny(p, claimed) {
				continue
			}
			fresh = append(fresh, p)
			n, c := measurePath(p)
			total += n
			count += c
		}
		if len(fresh) > 0 {
			cand.Paths = fresh
			cand.SizeBytes = total
			cand.ItemCount = count
			results = append(results, cand)
		}
	}

	// Filter out zero-size and cancelled candidates, set default selection.
	var candidates []Candidate
	for _, c := range results {
		if c.RuleID == "" || c.SizeBytes == 0 {
			continue
		}
		// Default-select only safe, primary-tier items.
		c.Selected = c.Tier == string(rule.TierPrimary)
		candidates = append(candidates, c)
	}

	sort.Slice(candidates, func(i, j int) bool {
		return candidates[i].SizeBytes > candidates[j].SizeBytes
	})

	return NewPlan(candidates), nil
}

// measureRule expands a rule's paths, applies safety checks, and measures size.
// Returns (Candidate, true) if the rule produced measurable content, or
// (Candidate{}, false) if it should be omitted (protected, missing, cancelled).
func (s *Scanner) measureRule(ctx context.Context, r *rule.Rule, home string) (Candidate, bool) {
	if ctx.Err() != nil {
		return Candidate{}, false
	}

	var paths []string
	for _, p := range r.Paths {
		expanded := expandHome(p, home)
		matches, err := expandGlob(expanded)
		if err != nil {
			continue
		}
		paths = append(paths, matches...)
	}

	// Safety: reject any path that violates the policy.
	if err := s.policy.CheckAll(paths); err != nil {
		// A protected path in a rule means the whole rule is unsafe to apply;
		// skip it. This is the hard invariant — even a buggy rule file
		// cannot produce a protected candidate.
		return Candidate{}, false
	}

	var total int64
	var count int
	for _, p := range paths {
		if ctx.Err() != nil {
			return Candidate{}, false
		}
		n, c := measurePath(p)
		total += n
		count += c
	}

	// Honour the MinMB threshold (if set).
	if r.MinMB > 0 && total < int64(r.MinMB)*1024*1024 {
		return Candidate{}, false
	}

	return Candidate{
		RuleID:      r.ID,
		Name:        r.Name,
		Tier:        string(r.Tier),
		Paths:       paths,
		SizeBytes:   total,
		ItemCount:   count,
		Regenerable: r.Regenerable,
		Impact:      r.Impact,
		HookName:    r.Hook,
	}, true
}

// measureGeneric measures all entries directly under a generic cache root.
// Each entry becomes a separate candidate. Entries below MinMB are skipped.
func (s *Scanner) measureGeneric(ctx context.Context, g rule.GenericCacheRoot, home string) (Candidate, bool) {
	if ctx.Err() != nil {
		return Candidate{}, false
	}

	root := expandHome(g.Root, home)
	if err := s.policy.Check(root); err != nil {
		return Candidate{}, false
	}

	entries, err := os.ReadDir(root)
	if err != nil {
		return Candidate{}, false
	}

	var paths []string
	var total int64
	var count int
	for _, e := range entries {
		p := filepath.Join(root, e.Name())
		if err := s.policy.Check(p); err != nil {
			continue
		}
		n, c := measurePath(p)
		if n < int64(g.MinMB)*1024*1024 {
			continue
		}
		paths = append(paths, p)
		total += n
		count += c
	}

	if len(paths) == 0 {
		return Candidate{}, false
	}

	return Candidate{
		RuleID:      "generic:" + filepath.Base(root),
		Name:        filepath.Base(root),
		Tier:        string(g.Tier),
		Paths:       paths,
		SizeBytes:   total,
		ItemCount:   count,
		Regenerable: true,
		Impact:      g.Impact,
	}, true
}

// measurePath walks path and returns its total size in bytes and file/dir count.
// Symlinks are not followed (Lstat). Missing paths contribute zero.
func measurePath(path string) (size int64, count int) {
	info, err := os.Lstat(path)
	if err != nil {
		return 0, 0
	}
	if info.Mode()&os.ModeSymlink != 0 {
		// Don't follow symlinks; measure the link itself (0 bytes typically).
		return 0, 1
	}
	if !info.IsDir() {
		return info.Size(), 1
	}

	_ = filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // skip unreadable entries
		}
		if d.Type()&fs.ModeSymlink != 0 {
			count++
			return nil // don't follow
		}
		count++
		if !d.IsDir() {
			if fi, err := d.Info(); err == nil {
				size += fi.Size()
			}
		}
		return nil
	})
	return size, count
}

// expandHome replaces a leading "~" with home.
func expandHome(path, home string) string {
	if path == "~" {
		return home
	}
	if len(path) >= 2 && path[0] == '~' && path[1] == '/' {
		return filepath.Join(home, path[2:])
	}
	return path
}

// expandGlob expands a glob pattern; if it has no glob metacharacters, it
// returns the path as-is (existence is checked during measurement).
func expandGlob(pattern string) ([]string, error) {
	if !hasGlobMeta(pattern) {
		return []string{pattern}, nil
	}
	matches, err := filepath.Glob(pattern)
	if err != nil {
		return nil, err
	}
	return matches, nil
}

// hasGlobMeta reports whether a pattern contains glob metacharacters.
func hasGlobMeta(s string) bool {
	for _, c := range s {
		switch c {
		case '*', '?', '[', ']':
			return true
		}
	}
	return false
}

// overlapsAny reports whether path is the same as, an ancestor of, or a
// descendant of any path in others. Used to prevent double-counting when a
// generic cache root and an explicit rule point at overlapping directories.
func overlapsAny(path string, others []string) bool {
	for _, o := range others {
		if path == o || isAncestor(path, o) || isAncestor(o, path) {
			return true
		}
	}
	return false
}

// isAncestor reports whether ancestor is a parent (at any depth) of path.
func isAncestor(ancestor, path string) bool {
	if ancestor == path {
		return false
	}
	return strings.HasPrefix(path, ancestor+string(filepath.Separator))
}
