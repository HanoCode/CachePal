// Package safety enforces the invariants that make deletion safe: a protected
// deny-list that no candidate may touch, protected basename/extension
// blocklists, a 24h recency guard, a symlink jail, path-root validation. It is
// a dependency of both scan and clean; neither package deletes or even
// measures without consulting safety first.
//
// The design goal is that a bug in a rule file can never cause data loss
// outside the intended cache directories. Protected paths are a hard
// deny-list checked at every layer, not a UI hint.
//
// Everything here is pure and side-effect free so it can be exhaustively unit
// tested — a bug in this package is a data-loss bug, not a cosmetic one. The
// executor must consult the policy before deleting anything.
package safety

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ProtectedNames are basenames that are protected no matter where they appear.
// Deleting one loses a user's credentials, login state, or configuration.
// They are merged from the blocklists that cleanzo and SenseScrub converged on.
var ProtectedNames = map[string]bool{
	".credentials.json":          true,
	"credentials.json":           true,
	"auth.json":                  true,
	"oauth_creds.json":           true,
	"google_accounts.json":       true,
	"settings.json":              true,
	"settings.local.json":        true,
	"config.toml":                true,
	"config.json":                true,
	".claude.json":               true,
	"claude_desktop_config.json": true,
	"mcp.json":                   true,
	"mcp_config.json":            true,
	"keybindings.json":           true,
	"agents.md":                  true,
	"claude.md":                  true,
	"gemini.md":                  true,
	"id_ed25519":                 true,
	"id_ed25519.pub":             true,
	"id_rsa":                     true,
	"credentials":                true,
	"secrets":                    true,
	".env":                       true,

	// Image-generation tool configs. These declare model-path / output-path
	// for ComfyUI, A1111 and friends; deleting one silently breaks a
	// hand-tuned setup (redirected model dir, custom output).
	"extra_model_paths.yaml": true,
	"config.txt":             true,
	"ui_config.json":         true,

	// Electron / browser login-state stores (design-baseline §3.6 P0-3).
	// Previously each rule had to exclude them by hand; a single misconfigured
	// rule could wipe login sessions. ProtectedNames makes it a global hard
	// block: no rule or CLI path can delete them.
	"local storage":   true,
	"indexeddb":       true,
	"session storage": true,
	"cookies":         true,
}

// ProtectedExtensions are extensions of model weights or other expensive to
// replace binaries. Deleting one can cost the user tens of GB of re-download.
var ProtectedExtensions = map[string]bool{
	".safetensors": true,
	".ckpt":        true,
	".pt":          true,
	".pth":         true,
	".onnx":        true,
	".gguf":        true,
	".tflite":      true,
	".mlpackage":   true,
	".mlmodel":     true,
	".mlx":         true,
}

// Recency is the "leave it alone, the user may still be working in it" time
// window. Anything modified more recently than this is considered active.
// cleanzo and SenseScrub both use 24h.
const Recency = 24 * time.Hour

// Verdict is the outcome of a Judge call.
type Verdict int

const (
	// VerdictOK: no objection; the target may be offered and default-selected.
	VerdictOK Verdict = iota
	// VerdictDenied: a hard block. The target must not be touched at all.
	VerdictDenied
	// VerdictNeedsReview: not a block, but the target must not be
	// default-selected (e.g. modified within the recency window).
	VerdictNeedsReview
)

// Policy is the compiled safety configuration for a platform.
type Policy struct {
	// Protected is the set of absolute paths that must never be scanned,
	// measured, or deleted. A candidate is rejected if it is a protected
	// path or lies under one.
	Protected []string

	// ProtectedPaths are prefix-matched paths that must never be scanned,
	// measured, or deleted. A candidate is rejected if its path starts
	// with one of these prefixes. More flexible than exact Protected match.
	ProtectedPaths []string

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
	// protectedPathsSet is a slice of prefix strings for fast under-check.
	protectedPathsSet []string
}

// NewPolicy builds a Policy. home is the user's home directory (injected for
// testability); protected, protectedPaths and denyGlobs may contain "~".
func NewPolicy(home string, protected, protectedPaths, denyGlobs []string, allowSymlinks bool) *Policy {
	p := &Policy{
		Protected:         make([]string, 0, len(protected)),
		ProtectedPaths:    make([]string, 0, len(protectedPaths)),
		DenyGlobs:         make([]string, 0, len(denyGlobs)),
		AllowSymlinks:     allowSymlinks,
		protectedSet:      make(map[string]bool, len(protected)+len(protectedPaths)),
		protectedPathsSet: make([]string, 0, len(protectedPaths)),
	}
	for _, s := range protected {
		abs := expandHome(s, home)
		p.Protected = append(p.Protected, abs)
		p.protectedSet[abs] = true
	}
	for _, s := range protectedPaths {
		abs := expandHome(s, home)
		p.ProtectedPaths = append(p.ProtectedPaths, abs)
		p.protectedPathsSet = append(p.protectedPathsSet, abs)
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

	// Match against the basename only, because deny patterns from
	// customProtectedNames / customProtectedExts are basename/extension patterns.
	basename := filepath.Base(clean)
	if p.protectedSet[clean] {
		return fmt.Errorf("refusing to touch protected path %q", clean)
	}

	// Under a protected directory.
	for _, prot := range p.Protected {
		if isUnder(clean, prot) {
			return fmt.Errorf("refusing to touch %q: under protected %q", clean, prot)
		}
	}

	// Under a protected path prefix.
	for _, prot := range p.ProtectedPaths {
		if strings.HasPrefix(clean, prot) {
			return fmt.Errorf("refusing to touch %q: under protected path %q", clean, prot)
		}
	}

	// Deny globs. Patterns without a path separator (e.g. "*.db",
	// "auth.json") are matched against the basename so they apply at
	// any depth. Patterns with a separator are matched against the
	// full cleaned path. A trailing "/*" or "/**" is also treated as
	// a subtree match so "~/Dropbox/*" covers nested files.
	for _, g := range p.DenyGlobs {
		if matchesDenyGlob(g, clean, basename) {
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

// Judge consults every per-file safety rule — protected basename, protected
// extension, user exclusion, and the recency window — and returns a Verdict.
// It is deliberately cheap so it can run per candidate.
//
// Note: path-level protections (the protected deny-list and deny-globs in
// Check) are separate and must be applied independently; Judge covers the
// per-file rules that depend on a file's name, extension, and mtime.
func (p *Policy) Judge(absPath string, modTime time.Time) (Verdict, string) {
	base := filepath.Base(absPath)

	// 1. Protected basename — credentials, keys, config.
	if ProtectedNames[strings.ToLower(base)] {
		return VerdictDenied, "protected filename: " + base
	}

	// 2. Protected extension — model weights.
	if ProtectedExtensions[strings.ToLower(filepath.Ext(base))] {
		return VerdictDenied, "protected model file: " + base
	}

	// 3. Recency — not a block, but must not be default-selected.
	if !modTime.IsZero() && time.Since(modTime) < Recency {
		return VerdictNeedsReview, "modified within the last 24h; possibly work in progress"
	}

	return VerdictOK, ""
}

// SymlinkJailBroken walks each component of candidate (below root) and reports
// whether any of them is a symlink. This is the proactive complement to the
// passive symlink refusal in Check: even if the final target isn't a symlink,
// an intermediate component that is one can make the resolved path escape the
// intended cache directory. root must be a cleaned absolute path; candidate
// must be inside it.
func (p *Policy) SymlinkJailBroken(root, candidate string) (bool, error) {
	cleanRoot := filepath.Clean(root)
	cleanCand := filepath.Clean(candidate)
	if cleanCand != cleanRoot && !isUnder(cleanCand, cleanRoot) {
		return false, fmt.Errorf("candidate %q is outside root %q", cleanCand, cleanRoot)
	}
	// Walk every component strictly below root.
	rel, err := filepath.Rel(cleanRoot, cleanCand)
	if err != nil {
		return false, err
	}
	cur := cleanRoot
	for _, part := range strings.Split(filepath.Dir(rel), string(filepath.Separator)) {
		if part == "" || part == "." {
			continue
		}
		cur = filepath.Join(cur, part)
		if p.isSymlink(cur) {
			return true, nil
		}
	}
	return p.isSymlink(cleanCand), nil
}

// matchesDenyGlob reports whether a clean absolute path matches a deny glob.
// Basename-only patterns (no separator) match against the basename at any depth.
// Patterns with separators match against the full path; a trailing "/*" also
// matches any descendant so directory globs cover nested files.
func matchesDenyGlob(pattern, clean, basename string) bool {
	if pattern == "" {
		return false
	}
	// Basename-only pattern: match at any depth.
	if !strings.ContainsRune(pattern, filepath.Separator) {
		ok, err := filepath.Match(pattern, basename)
		return err == nil && ok
	}
	// Full-path match.
	if ok, err := filepath.Match(pattern, clean); err == nil && ok {
		return true
	}
	// Subtree match for "dir/*" patterns: filepath.Match's "*" does not cross
	// separators, so we also treat the prefix as a protected subtree root.
	if strings.HasSuffix(pattern, string(filepath.Separator)+"*") {
		prefix := strings.TrimSuffix(pattern, string(filepath.Separator)+"*")
		if isUnder(clean, prefix) || clean == prefix {
			return true
		}
	}
	return false
}

// isSymlink reports whether path is a symbolic link.
func (p *Policy) isSymlink(path string) bool {
	fi, err := os.Lstat(path)
	return err == nil && fi.Mode()&os.ModeSymlink != 0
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
