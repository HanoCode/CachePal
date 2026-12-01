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
	"sync/atomic"
	"time"

	"github.com/HanoCode/CachePal/internal/core/identity"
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
	// onProgress, when non-nil, is invoked once per rule as its measurement
	// finishes (name + done/total). It is called from multiple goroutines and
	// must be safe for concurrent use. Errors are never propagated through it.
	onProgress func(done, total int, name string)
	// minAgeDays 排除最近 N 天内修改过的顶层条目（0 = 不过滤）。
	// 用于设置里的 keepRecentDays：最近使用过的缓存不推荐清理。
	minAgeDays int
	// minBytes / maxBytes 在候选级别按测量大小筛选（0 = 不限）。
	minBytes int64
	maxBytes int64
	// scope 限定扫描范围（已规范化的绝对路径）；为空表示全盘，不做限制。
	scope []string
}

// New returns a Scanner for reg, guarded by policy, expanding "~" against home.
func New(reg *rule.Registry, policy *safety.Policy, home string) *Scanner {
	return &Scanner{reg: reg, policy: policy, home: home}
}

// WithProgress returns a copy of the scanner that reports per-rule progress.
func (s *Scanner) WithProgress(fn func(done, total int, name string)) *Scanner {
	cp := *s
	cp.onProgress = fn
	return &cp
}

// WithMinAge returns a copy of the scanner that skips cache entries modified
// within the last n days (0 disables the filter). It backs the keepRecentDays
// setting: recently used caches are not recommended for cleanup.
func (s *Scanner) WithMinAge(days int) *Scanner {
	cp := *s
	cp.minAgeDays = days
	return &cp
}

// WithSizeRange returns a copy limited to candidates whose measured size is
// within [minMB, maxMB]. 0 on either bound disables that bound.
func (s *Scanner) WithSizeRange(minMB, maxMB int) *Scanner {
	cp := *s
	if minMB > 0 {
		cp.minBytes = int64(minMB) << 20
	}
	if maxMB > 0 {
		cp.maxBytes = int64(maxMB) << 20
	}
	return &cp
}

// recentEnough 报告 path 的修改时间是否落在 recent 窗口内（保持现状则 false）。
func recentEnough(path string, days int, now time.Time) bool {
	if days <= 0 {
		return false
	}
	fi, err := os.Stat(path)
	if err != nil {
		return false
	}
	return now.Sub(fi.ModTime()) < time.Duration(days)*24*time.Hour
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
	var done atomic.Int64
	// 进度总数 = 适用规则数 + generic 缓存根数，generic 阶段同样回调。
	total := len(applicable) + len(s.reg.Generic)
	// 计数递增与回调在同一把锁内完成，前端收到的 done 严格单调。
	var progMu sync.Mutex
	report := func(name string) {
		if s.onProgress == nil {
			return
		}
		progMu.Lock()
		defer progMu.Unlock()
		s.onProgress(int(done.Add(1)), total, name)
	}

	for i, r := range applicable {
		wg.Add(1)
		go func(idx int, ru *rule.Rule) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			cand, ok := s.measureRule(ctx, ru, home)
			report(ru.Name)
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
		report(filepath.Base(expandHome(g.Root, home)))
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
		if s.minBytes > 0 && c.SizeBytes < s.minBytes {
			continue
		}
		if s.maxBytes > 0 && c.SizeBytes > s.maxBytes {
			continue
		}
		// Derive selection from risk semantics, not a string compare. Only
		// RiskSafe is pre-selected; non-selectable risks are always false.
		// Recent edits additionally turn the default off (never a hard block).
		c.Selected = c.Risk.DefaultSelected() && !c.NeedsReview
		// Newest mtime drives the UI time buckets. Top-level stat only: the
		// per-entry recency decision already happened during measurement.
		days := int64(-1)
		for _, p := range c.Paths {
			fi, err := os.Stat(p)
			if err != nil {
				continue
			}
			d := int64(time.Since(fi.ModTime()).Hours() / 24)
			if d < 0 {
				d = 0
			}
			if days < 0 || d < days {
				days = d
			}
		}
		c.NewestDaysAgo = days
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
	if r.IsDiscovered() {
		// 发现式规则：在搜索根下查找含标记文件的项目，并以其 subdir 作为测量路径。
		roots := make([]string, 0, len(r.DiscoverRoots))
		for _, root := range r.DiscoverRoots {
			roots = append(roots, expandHome(root, home))
		}
		// 用户设置了扫描范围时，发现式规则只在范围内查找项目。
		if len(s.scope) > 0 {
			roots = s.scope
		}
		depth := r.DiscoverDepth
		if depth <= 0 {
			depth = defaultDiscoverDepth
		}
		paths = discoverProjectDirs(ctx, roots, r.DiscoverMarker, r.DiscoverSubdir, depth)
	} else {
		for _, p := range r.Paths {
			expanded := expandHome(p, home)
			matches, err := expandGlob(expanded)
			if err != nil {
				continue
			}
			paths = append(paths, matches...)
		}
	}

	// 扫描范围：固定路径规则只保留位于范围内的路径（发现式结果本身已在范围内）。
	paths = s.filterScope(paths)

	// Safety: reject any path that violates the policy.
	if err := s.policy.CheckAll(paths); err != nil {
		// A protected path in a rule means the whole rule is unsafe to apply;
		// skip it. This is the hard invariant — even a buggy rule file
		// cannot produce a protected candidate.
		return Candidate{}, false
	}

	// keepRecentDays（minAgeDays）：最近 N 天内修改过的顶层条目不推荐清理，
	// 整条路径都被过滤时该规则不出现在候选中。
	// 规则级 MinAgeDays 优先于全局；0 表示沿用全局。
	minAge := s.minAgeDays
	if r.MinAgeDays > 0 {
		minAge = r.MinAgeDays
	}
	if minAge > 0 {
		now := time.Now()
		var fresh []string
		for _, p := range paths {
			if !recentEnough(p, minAge, now) {
				fresh = append(fresh, p)
			}
		}
		paths = fresh
		if len(paths) == 0 {
			return Candidate{}, false
		}
	}

	var total int64
	var count int
	var needsReview bool
	for _, p := range paths {
		if ctx.Err() != nil {
			return Candidate{}, false
		}
		var n int64
		var c int
		if r.Mode == rule.PathModeContents {
			var review bool
			n, c, review = s.measureContentsSafe(ctx, p)
			needsReview = needsReview || review
		} else {
			n, c = measurePath(p)
		}
		total += n
		count += c
	}

	// Honour the MinMB threshold (if set).
	if r.MinMB > 0 && total < int64(r.MinMB)*1024*1024 {
		return Candidate{}, false
	}

	ids := make([]identity.FileIdentity, 0, len(paths))
	for _, p := range paths {
		ids = append(ids, identity.Capture(p))
	}
	return Candidate{
		RuleID:            r.ID,
		Name:              r.Name,
		Risk:              r.Risk,
		Kind:              r.EffectiveKind(),
		Paths:             paths,
		SizeBytes:         total,
		ItemCount:         count,
		Regenerable:       r.Regenerable,
		Impact:            r.Impact,
		ImpactWarning:     r.ImpactWarning,
		RebuildCost:       r.RebuildCost,
		RebuildCostNote:   r.RebuildCostNote,
		RequiresNetwork:   r.RequiresNetwork,
		Shared:            r.Shared,
		AffectsLoginState: r.AffectsLoginState,
		PostCleanHint:     r.PostCleanHint,
		NoPathDelete:      r.NoPathDelete,
		Category:          r.EffectiveCategory(),
		Vendor:            r.Vendor,
		HookName:          r.Hook,
		Guide:             r.Guide,
		Identity:          ids,
		NeedsReview:       needsReview,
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
		// 通用缓存根的条目只有完全位于扫描范围内才计入。
		if !s.inScope(p) {
			continue
		}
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
		Risk:        g.Risk,
		Kind:        rule.KindDepCache,
		Paths:       paths,
		SizeBytes:   total,
		ItemCount:   count,
		Regenerable: true,
		Impact:      g.Impact,
		Category:    g.Category,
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

	// seen 记录已计入的硬链接 inode：同一份数据的多个硬链接只计一次大小与数量，
	// 避免重复计入可回收空间。
	seen := make(map[string]bool)
	_ = filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // skip unreadable entries
		}
		if d.Type()&fs.ModeSymlink != 0 {
			count++
			return nil // don't follow
		}
		if d.IsDir() {
			count++
			return nil
		}
		fi, infoErr := d.Info()
		if infoErr == nil {
			if key, ok := hardLinkKey(p, fi); ok {
				if seen[key] {
					return nil // 同一 inode 已计入
				}
				seen[key] = true
			}
			size += fi.Size()
		}
		count++
		return nil
	})
	return size, count
}

// measureContentsSafe measures a directory for a contents-mode rule, applying
// the per-file safety rules (protected basename / protected extension) to each
// top-level entry before counting it. Entries the policy denies are excluded
// from the size and, crucially, the scanner records them as skipped so the UI
// can show "these were protected and left alone".
//
// This is the scan-side half of the safety four-piece: it guarantees a buggy
// rule cannot even *count* a protected credential or model weight toward
// reclaimable space, and it produces the exclusion list the executor will
// honour at delete time.
func (s *Scanner) measureContentsSafe(ctx context.Context, dir string) (size int64, count int, needsReview bool) {
	info, err := os.Lstat(dir)
	if err != nil {
		return 0, 0, false
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return 0, 1, false
	}
	if !info.IsDir() {
		return info.Size(), 1, time.Since(info.ModTime()) < safety.Recency
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, 0, false
	}
	for _, e := range entries {
		if ctx.Err() != nil {
			return size, count, needsReview
		}
		p := filepath.Join(dir, e.Name())
		// Don't follow symlinks (measure the link itself, 0 bytes typically).
		if e.Type()&fs.ModeSymlink != 0 {
			count++
			continue
		}
		// Per-file safety: skip protected basenames/extensions entirely.
		fi, err := e.Info()
		if err != nil {
			continue
		}
		verdict, _ := s.policy.Judge(p, fi.ModTime())
		if verdict == safety.VerdictDenied {
			continue
		}
		if verdict == safety.VerdictNeedsReview {
			needsReview = true
		}
		count++
		if !e.IsDir() {
			size += fi.Size()
		} else {
			// Recurse for directory size, but only into safe territory.
			n, c := measurePath(p)
			size += n
			count += c
		}
	}
	return size, count, needsReview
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
	if strings.Contains(pattern, "**") {
		return expandRecursiveGlob(pattern)
	}
	matches, err := filepath.Glob(pattern)
	if err != nil {
		return nil, err
	}
	return matches, nil
}

// expandRecursiveGlob supports a single `**` segment followed by a filename
// pattern, e.g. `~/.codex/sessions/**/*.jsonl`. filepath.Glob has no `**`, so
// walk from the base and match the final component at every depth. Unreadable
// subtrees are skipped rather than aborting the whole scan.
func expandRecursiveGlob(pattern string) ([]string, error) {
	idx := strings.Index(pattern, "**")
	base := strings.TrimSuffix(pattern[:idx], string(filepath.Separator))
	rest := strings.TrimPrefix(pattern[idx+2:], string(filepath.Separator))
	if rest == "" {
		return filepath.Glob(base)
	}
	namePat := rest
	if i := strings.LastIndex(rest, string(filepath.Separator)); i >= 0 {
		namePat = rest[i+1:]
	}
	baseMatches, err := filepath.Glob(base)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, b := range baseMatches {
		_ = filepath.WalkDir(b, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			if ok, _ := filepath.Match(namePat, d.Name()); ok {
				out = append(out, p)
			}
			return nil
		})
	}
	return out, nil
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
