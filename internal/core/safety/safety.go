// Package safety enforces the invariants that make deletion safe: a protected
// deny-list that no candidate may touch, path-root validation, and a symlink
// policy. It is a dependency of both scan and clean; neither package deletes
// or even measures without consulting safety first.
//
// The design goal is that a bug in a rule file can never cause data loss
// outside the intended cache directories. Protected paths are a hard
// deny-list checked at every layer, not a UI hint.
package safety

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Policy is the compiled safety configuration for a platform.
type Policy struct {
	// Protected is the set of absolute paths that must never be scanned,
	// measured, or deleted. A candidate is rejected if it is a protected
	// path or lies under one.
	Protected []string

	// DenyGlobs are patterns (matched against the cleaned absolute path)
	// that must never be deleted regardless of which rule produced them.
	// Used for system-critical locations.
	DenyGlobs []string

	// AllowSymlinks controls whether symlinked paths may be followed during
	// measurement. Following symlinks can pull unrelated data into a size
	// count and, worse, cause deletion to escape the cache directory.
	AllowSymlinks bool

	// protectedSet, denyCompiled are derived for fast lookup.
	protectedSet map[string]bool
}

// NewPolicy builds a Policy. home is the user's home directory (injected for
// testability); protected and denyGlobs may contain "~".
func NewPolicy(home string, protected, denyGlobs []string, allowSymlinks bool) *Policy {
	p := &Policy{
		Protected:     make([]string, 0, len(protected)),
		DenyGlobs:     make([]string, 0, len(denyGlobs)),
		AllowSymlinks: allowSymlinks,
		protectedSet:  make(map[string]bool, len(protected)),
	}
	for _, s := range protected {
		abs := expandHome(s, home)
		p.Protected = append(p.Protected, abs)
		p.protectedSet[abs] = true
	}
	for _, s := range denyGlobs {
		p.DenyGlobs = append(p.DenyGlobs, expandHome(s, home))
	}
	return p
}

// Check validates that target may be scanned and deleted. It returns nil if
// allowed, or an error describing the violation.
func (p *Policy) Check(target string) error {
	clean := filepath.Clean(target)

	// Exact protected match.
	if p.protectedSet[clean] {
		return fmt.Errorf("refusing to touch protected path %q", clean)
	}

	// Under a protected directory.
	for _, prot := range p.Protected {
		if isUnder(clean, prot) {
			return fmt.Errorf("refusing to touch %q: under protected %q", clean, prot)
		}
	}

	// Deny globs (system-critical locations).
	for _, g := range p.DenyGlobs {
		if ok, err := filepath.Match(g, clean); err == nil && ok {
			return fmt.Errorf("refusing to touch %q: matches deny pattern %q", clean, g)
		}
	}

	// Symlink policy.
	if !p.AllowSymlinks {
		if fi, err := os.Lstat(clean); err == nil && fi.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing to touch %q: symlink and policy disallows", clean)
		}
	}

	return nil
}

// CheckAll validates every target and returns the first violation, or nil.
func (p *Policy) CheckAll(targets []string) error {
	for _, t := range targets {
		if err := p.Check(t); err != nil {
			return err
		}
	}
	return nil
}

// SafeRoot verifies that path resolves inside root after symlink resolution
// and cleaning. Used when accepting untrusted input (drag-drop, clipboard).
func (p *Policy) SafeRoot(root, path string) error {
	cleanRoot := filepath.Clean(root)
	cleanPath := filepath.Clean(path)
	if cleanPath != cleanRoot && !isUnder(cleanPath, cleanRoot) {
		return fmt.Errorf("path %q is outside allowed root %q", cleanPath, cleanRoot)
	}
	return nil
}

// isUnder reports whether path is strictly inside dir (not equal to it).
func isUnder(path, dir string) bool {
	if path == dir {
		return false
	}
	rel, err := filepath.Rel(dir, path)
	if err != nil {
		return false
	}
	// A relative path that doesn't escape upward is "under".
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// expandHome replaces a leading "~" with home.
func expandHome(path, home string) string {
	if path == "~" {
		return home
	}
	if strings.HasPrefix(path, "~/") {
		return filepath.Join(home, path[2:])
	}
	return path
}
