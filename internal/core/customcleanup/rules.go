// Package customcleanup implements MangoDisk-compatible user-authored cleanup
// rules: multiple directories, filename globs, size range, modified-age filter,
// recursion and empty-directory cleanup. The package is pure filesystem logic;
// policy/safety checks are injected by the services layer.
package customcleanup

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	SchemaVersion      = 1
	MaxRules           = 20
	MaxRootsPerRule    = 8
	MaxPatternsPerRule = 16
	MaxTextLength      = 80
	MaxFilterDays      = 3650
	MaxEntriesPerRule  = 20000
	ModifiedModeAny    = "any"
	ModifiedModeOlder  = "olderThan"
	ModifiedModeNewer  = "newerThan"
)

var (
	ruleIDPattern = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)
)

// ModifiedTime is the file modification-age filter of a rule.
// Days is ignored when Mode == "any".
type ModifiedTime struct {
	Mode string `json:"mode"`
	Days int    `json:"days,omitempty"`
}

// Rule is one custom cleanup rule. Sizes are bytes; nil means no limit.
type Rule struct {
	SchemaVersion          int          `json:"schemaVersion"`
	ID                     string       `json:"id"`
	Name                   string       `json:"name"`
	Roots                  []string     `json:"roots"`
	NamePatterns           []string     `json:"namePatterns"`
	MinimumBytes           *int64       `json:"minimumBytes"`
	MaximumBytes           *int64       `json:"maximumBytes"`
	ModifiedTime           ModifiedTime `json:"modifiedTime"`
	Recursive              bool         `json:"recursive"`
	RemoveEmptyDirectories bool         `json:"removeEmptyDirectories"`
	// SameFilesystem 让每个根只扫描同一挂载点；跨设备子目录整棵跳过。
	SameFilesystem bool `json:"sameFilesystem"`
}

// Preferences is the persisted rule set shared by every custom-cleanup entry
// point (deep clean, large files, duplicates, projects, disk analysis).
type Preferences struct {
	SchemaVersion        int    `json:"schemaVersion"`
	IncludeStandardRules bool   `json:"includeStandardRules"`
	Rules                []Rule `json:"rules"`
}

// ScanResult is the authoritative scope produced by a successful scan.
// MissingRoots counts distinct directories that no longer exist; they are
// skipped for this scan but stay in the saved rules.
type ScanResult struct {
	Files            []Entry  `json:"files"`
	EmptyDirectories []string `json:"emptyDirectories"`
	MissingRoots     int      `json:"missingRoots"`
	ScannedFiles     int64    `json:"scannedFiles"`
	ScannedBytes     int64    `json:"scannedBytes"`
	Truncated        bool     `json:"truncated"`
}

// Entry is one file matched by a rule.
type Entry struct {
	Name       string `json:"name"`
	Path       string `json:"path"`
	ParentPath string `json:"parentPath"`
	Size       int64  `json:"size"`
	Modified   string `json:"modified"`
	RuleID     string `json:"ruleId"`
	RuleName   string `json:"ruleName"`
}

// Validate enforces the same limits as the reference implementation before a
// rule set reaches the filesystem.
func Validate(p Preferences) error {
	if p.SchemaVersion != SchemaVersion {
		return fmt.Errorf("unsupported custom cleanup schema version %d", p.SchemaVersion)
	}
	if len(p.Rules) > MaxRules {
		return fmt.Errorf("too many custom cleanup rules (max %d)", MaxRules)
	}
	ids := make(map[string]bool, len(p.Rules))
	for i := range p.Rules {
		if err := validateRule(&p.Rules[i], ids); err != nil {
			return fmt.Errorf("rule %d: %w", i+1, err)
		}
	}
	return nil
}

func validateRule(r *Rule, ids map[string]bool) error {
	if !ruleIDPattern.MatchString(r.ID) {
		return errors.New("invalid rule id")
	}
	if ids[r.ID] {
		return errors.New("duplicate rule id")
	}
	ids[r.ID] = true
	name := strings.TrimSpace(r.Name)
	if name == "" || len([]rune(name)) > MaxTextLength {
		return errors.New("invalid rule name")
	}
	if len(r.Roots) == 0 || len(r.Roots) > MaxRootsPerRule {
		return errors.New("invalid directory count")
	}
	for _, root := range r.Roots {
		if err := validateRoot(root); err != nil {
			return err
		}
	}
	if len(r.NamePatterns) == 0 || len(r.NamePatterns) > MaxPatternsPerRule {
		return errors.New("invalid filename pattern count")
	}
	for _, pattern := range r.NamePatterns {
		pattern = strings.TrimSpace(pattern)
		if pattern == "" || len([]rune(pattern)) > MaxTextLength ||
			strings.ContainsAny(pattern, `/\\`) || strings.Contains(pattern, "**") {
			return fmt.Errorf("invalid filename pattern %q", pattern)
		}
		if _, err := filepath.Match(pattern, "probe"); err != nil {
			return fmt.Errorf("invalid filename pattern %q", pattern)
		}
	}
	if r.MinimumBytes != nil && r.MaximumBytes != nil && *r.MinimumBytes > *r.MaximumBytes {
		return errors.New("minimum size exceeds maximum size")
	}
	if r.MinimumBytes != nil && *r.MinimumBytes < 0 {
		return errors.New("negative minimum size")
	}
	if r.MaximumBytes != nil && *r.MaximumBytes < 0 {
		return errors.New("negative maximum size")
	}
	switch r.ModifiedTime.Mode {
	case ModifiedModeAny:
	case ModifiedModeOlder, ModifiedModeNewer:
		if r.ModifiedTime.Days < 1 || r.ModifiedTime.Days > MaxFilterDays {
			return errors.New("invalid modification age")
		}
	default:
		return errors.New("invalid modification mode")
	}
	return nil
}

// validateRoot rejects relative paths, ".." traversal and null bytes. Links
// and permissions are checked during scanning, where the real filesystem is
// inspected from the volume down.
func validateRoot(root string) error {
	root = strings.TrimSpace(root)
	if root == "" || !filepath.IsAbs(root) || strings.ContainsRune(root, 0) {
		return fmt.Errorf("invalid directory %q", root)
	}
	// Check the raw input: filepath.Clean would silently resolve "..".
	for _, part := range strings.Split(root, string(filepath.Separator)) {
		if part == ".." {
			return fmt.Errorf("invalid directory %q", root)
		}
	}
	return nil
}

// Normalize trims text, deduplicates and collapses nested roots per rule.
// Rule order is preserved as authored by the user.
func Normalize(p Preferences) Preferences {
	out := Preferences{
		SchemaVersion:        SchemaVersion,
		IncludeStandardRules: p.IncludeStandardRules,
		Rules:                make([]Rule, 0, len(p.Rules)),
	}
	for _, r := range p.Rules {
		r.SchemaVersion = SchemaVersion
		r.ID = strings.TrimSpace(r.ID)
		r.Name = strings.TrimSpace(r.Name)
		for i := range r.Roots {
			r.Roots[i] = filepath.Clean(strings.TrimSpace(r.Roots[i]))
		}
		for i := range r.NamePatterns {
			r.NamePatterns[i] = strings.TrimSpace(r.NamePatterns[i])
		}
		seen := map[string]bool{}
		roots := make([]string, 0, len(r.Roots))
		for _, root := range r.Roots {
			if root == "" || seen[root] {
				continue
			}
			seen[root] = true
			roots = append(roots, root)
		}
		// A parent covers any descendant already added.
		sort.Slice(roots, func(i, j int) bool { return len(roots[i]) < len(roots[j]) })
		collapsed := make([]string, 0, len(roots))
		for _, root := range roots {
			covered := false
			for _, kept := range collapsed {
				if isSameOrChild(root, kept) {
					covered = true
					break
				}
			}
			if !covered {
				collapsed = append(collapsed, root)
			}
		}
		r.Roots = collapsed
		if r.ModifiedTime.Mode == "" {
			r.ModifiedTime.Mode = ModifiedModeAny
		}
		out.Rules = append(out.Rules, r)
	}
	return out
}

func isSameOrChild(path, parent string) bool {
	path = filepath.Clean(path)
	parent = filepath.Clean(parent)
	if path == parent {
		return true
	}
	rel, err := filepath.Rel(parent, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// Matches reports whether a file satisfies all filters of a rule.
func Matches(r *Rule, name string, size int64, modified time.Time, now time.Time) bool {
	matched := false
	for _, pattern := range r.NamePatterns {
		if ok, err := filepath.Match(strings.TrimSpace(pattern), name); err == nil && ok {
			matched = true
			break
		}
	}
	if !matched {
		return false
	}
	if r.MinimumBytes != nil && size < *r.MinimumBytes {
		return false
	}
	if r.MaximumBytes != nil && size > *r.MaximumBytes {
		return false
	}
	switch r.ModifiedTime.Mode {
	case ModifiedModeOlder:
		if now.Sub(modified) < time.Duration(r.ModifiedTime.Days)*24*time.Hour {
			return false
		}
	case ModifiedModeNewer:
		if now.Sub(modified) > time.Duration(r.ModifiedTime.Days)*24*time.Hour {
			return false
		}
	}
	return true
}
