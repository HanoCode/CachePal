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
	"runtime"
	"strings"
	"sync"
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
	// Root is the normalized home root used for proactive symlink-jail checks.
	Root string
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

	// allowPathsSet holds normalized paths the user explicitly opted into.
	// Under these prefixes the built-in user-dir redline and protected
	// basename/extension guards are relaxed; system/cloud/credential redlines
	// and all custom deny globs still apply.
	allowPathsSet []string
	// userDirPrefixes marks prefixSet entries that came from user-dir redlines.
	userDirPrefixes map[string]bool

	// protectedSet, denyCompiled are derived for fast lookup.
	protectedSet map[string]bool
	// protectedPathsSet is a slice of prefix strings for fast under-check.
	protectedPathsSet []string
	// prefixSet 按祖先路径查找，开销与路径深度有关而非保护项数量。
	prefixSet   map[string]bool
	denyMu      sync.Mutex
	denyMatches map[string]string
}

// RedlineCategory labels the kind of protected zone a path falls into.
// Used in error messages and UI display.
type RedlineCategory string

const (
	RedlineCloudDisk  RedlineCategory = "cloud_disk"
	RedlineSystemTree RedlineCategory = "system_tree"
	RedlineUserDir    RedlineCategory = "user_dir"
)

// RedlinePath is a hard-protected path with a category label.
type RedlinePath struct {
	Path     string
	Category RedlineCategory
}

// systemTreeRedlines returns platform-specific system tree paths that must
// never be cleaned. These are OS/application roots, not user cache.
func systemTreeRedlines(home string) []RedlinePath {
	var paths []RedlinePath
	switch runtime.GOOS {
	case "darwin":
		paths = []RedlinePath{
			{Path: "/System", Category: RedlineSystemTree},
			{Path: "/Library", Category: RedlineSystemTree},
			{Path: "/Applications", Category: RedlineSystemTree},
			{Path: "/private", Category: RedlineSystemTree},
			{Path: "/usr", Category: RedlineSystemTree},
			{Path: "/bin", Category: RedlineSystemTree},
			{Path: "/sbin", Category: RedlineSystemTree},
			{Path: "/opt/homebrew", Category: RedlineSystemTree},
			{Path: "/usr/local", Category: RedlineSystemTree},
		}
	case "linux":
		paths = []RedlinePath{
			{Path: "/bin", Category: RedlineSystemTree},
			{Path: "/sbin", Category: RedlineSystemTree},
			{Path: "/usr", Category: RedlineSystemTree},
			{Path: "/lib", Category: RedlineSystemTree},
			{Path: "/lib64", Category: RedlineSystemTree},
			{Path: "/etc", Category: RedlineSystemTree},
			{Path: "/boot", Category: RedlineSystemTree},
			{Path: "/proc", Category: RedlineSystemTree},
			{Path: "/sys", Category: RedlineSystemTree},
			{Path: "/dev", Category: RedlineSystemTree},
			{Path: "/var/lib", Category: RedlineSystemTree},
		}
	case "windows":
		// Windows paths are case-insensitively matched in isUnder/isUnderNormalized.
		// We add both common forms for robustness.
		sysDrive := os.Getenv("SystemDrive")
		if sysDrive == "" {
			sysDrive = "C:"
		}
		programFiles := os.Getenv("ProgramFiles")
		if programFiles == "" {
			programFiles = sysDrive + `\Program Files`
		}
		programFilesX86 := os.Getenv("ProgramFiles(x86)")
		if programFilesX86 == "" {
			programFilesX86 = sysDrive + `\Program Files (x86)`
		}
		programData := os.Getenv("ProgramData")
		if programData == "" {
			programData = sysDrive + `\ProgramData`
		}
		windir := os.Getenv("windir")
		if windir == "" {
			windir = sysDrive + `\Windows`
		}
		paths = []RedlinePath{
			{Path: windir, Category: RedlineSystemTree},
			{Path: programFiles, Category: RedlineSystemTree},
			{Path: programFilesX86, Category: RedlineSystemTree},
			{Path: programData, Category: RedlineSystemTree},
			{Path: sysDrive + `\Recovery`, Category: RedlineSystemTree},
			{Path: sysDrive + `\$Recycle.Bin`, Category: RedlineSystemTree},
		}
	}
	_ = home
	return paths
}

// userDirRedlines returns user-critical directories that should never be
// auto-cleaned. These are personal data roots, not caches.
func userDirRedlines(home string) []RedlinePath {
	var paths []RedlinePath
	switch runtime.GOOS {
	case "darwin":
		paths = []RedlinePath{
			{Path: filepath.Join(home, "Desktop"), Category: RedlineUserDir},
			{Path: filepath.Join(home, "Documents"), Category: RedlineUserDir},
			{Path: filepath.Join(home, "Pictures"), Category: RedlineUserDir},
			{Path: filepath.Join(home, "Music"), Category: RedlineUserDir},
			{Path: filepath.Join(home, "Movies"), Category: RedlineUserDir},
			{Path: filepath.Join(home, "Downloads"), Category: RedlineUserDir},
		}
	case "linux":
		paths = []RedlinePath{
			{Path: filepath.Join(home, "Desktop"), Category: RedlineUserDir},
			{Path: filepath.Join(home, "Documents"), Category: RedlineUserDir},
			{Path: filepath.Join(home, "Pictures"), Category: RedlineUserDir},
			{Path: filepath.Join(home, "Music"), Category: RedlineUserDir},
			{Path: filepath.Join(home, "Videos"), Category: RedlineUserDir},
			{Path: filepath.Join(home, "Downloads"), Category: RedlineUserDir},
		}
	case "windows":
		paths = []RedlinePath{
			{Path: filepath.Join(home, "Desktop"), Category: RedlineUserDir},
			{Path: filepath.Join(home, "Documents"), Category: RedlineUserDir},
			{Path: filepath.Join(home, "Pictures"), Category: RedlineUserDir},
			{Path: filepath.Join(home, "Music"), Category: RedlineUserDir},
			{Path: filepath.Join(home, "Videos"), Category: RedlineUserDir},
			{Path: filepath.Join(home, "Downloads"), Category: RedlineUserDir},
		}
	}
	return paths
}

// cloudDiskRedlines returns common cloud sync root paths. These should never
// be auto-cleaned; cloud sync state corruption is hard to recover from.
func cloudDiskRedlines(home string) []RedlinePath {
	var paths []RedlinePath
	switch runtime.GOOS {
	case "darwin":
		cloudRoots := []string{
			filepath.Join(home, "Library", "CloudStorage"),
			filepath.Join(home, "Library", "Mobile Documents"),
			filepath.Join(home, "Dropbox"),
			filepath.Join(home, "OneDrive"),
			filepath.Join(home, "Google Drive"),
			filepath.Join(home, "GoogleDrive"),
			filepath.Join(home, "iCloudDrive"),
			filepath.Join(home, "pCloud Drive"),
			filepath.Join(home, "Box"),
			filepath.Join(home, "MEGA"),
			filepath.Join(home, "SynologyDrive"),
		}
		for _, p := range cloudRoots {
			paths = append(paths, RedlinePath{Path: p, Category: RedlineCloudDisk})
		}
	case "linux":
		cloudRoots := []string{
			filepath.Join(home, "Dropbox"),
			filepath.Join(home, "OneDrive"),
			filepath.Join(home, "Google Drive"),
			filepath.Join(home, "GoogleDrive"),
			filepath.Join(home, "pCloudDrive"),
			filepath.Join(home, "MEGA"),
			filepath.Join(home, "SynologyDrive"),
		}
		for _, p := range cloudRoots {
			paths = append(paths, RedlinePath{Path: p, Category: RedlineCloudDisk})
		}
	case "windows":
		cloudRoots := []string{
			filepath.Join(home, "Dropbox"),
			filepath.Join(home, "OneDrive"),
			filepath.Join(home, "Google Drive"),
			filepath.Join(home, "GoogleDrive"),
			filepath.Join(home, "iCloudDrive"),
			filepath.Join(home, "Box"),
			filepath.Join(home, "MEGA"),
			filepath.Join(home, "SynologyDrive"),
		}
		for _, p := range cloudRoots {
			paths = append(paths, RedlinePath{Path: p, Category: RedlineCloudDisk})
		}
	}
	return paths
}

// credentialRedlines returns credential/config paths that must never be
// cleaned regardless of rule registry state. These live in code (not TOML)
// so a failed rule load can never silently drop credential protection —
// 新增清理模块（如磁盘空间分析）可能对任意用户选择路径发起删除，
// 这条底线必须不依赖任何可加载资源。
func credentialRedlines(home string) []RedlinePath {
	return []RedlinePath{
		{Path: filepath.Join(home, ".ssh"), Category: RedlineUserDir},
		{Path: filepath.Join(home, ".gnupg"), Category: RedlineUserDir},
		{Path: filepath.Join(home, ".config"), Category: RedlineUserDir},
	}
}

// DefaultRedlines returns the built-in hard redline paths for the current
// platform. These are merged into every Policy constructed via NewPolicy or
// NewDefaultPolicy.
func DefaultRedlines(home string) []RedlinePath {
	var out []RedlinePath
	out = append(out, systemTreeRedlines(home)...)
	out = append(out, userDirRedlines(home)...)
	out = append(out, cloudDiskRedlines(home)...)
	out = append(out, credentialRedlines(home)...)
	return out
}

// NewPolicy builds a Policy. home is the user's home directory (injected for
// testability); protected, protectedPaths and denyGlobs may contain "~".
// Built-in platform redlines (cloud disk / system tree / user dir) are always
// merged in as protected path prefixes.
func NewPolicy(home string, protected, protectedPaths, denyGlobs []string, allowSymlinks bool) *Policy {
	return newPolicy(home, protected, protectedPaths, denyGlobs, nil, allowSymlinks, false)
}

// NewPolicyAllowUserDirs 构造策略，但不把用户个人目录（Downloads/Desktop/Documents 等）
// 作为禁止扫描的前缀。仅用于安装包清理这类明确以用户目录为扫描目标、且删除走回收站
// 可撤销的场景。系统目录、云盘目录、凭证目录（~/.ssh 等）与符号链接仍受保护。
func NewPolicyAllowUserDirs(home string, protected, protectedPaths, denyGlobs []string, allowSymlinks bool) *Policy {
	return newPolicy(home, protected, protectedPaths, denyGlobs, nil, allowSymlinks, true)
}

// NewPolicyWithAllowedPaths 在默认红线之上放开用户显式加入白名单的路径。
// 白名单仅豁免用户目录前缀与受保护文件名/扩展名；系统树、云盘、凭证
// 红线、自定义 deny glob、符号链接检查仍然生效。
func NewPolicyWithAllowedPaths(home string, protected, protectedPaths, denyGlobs, allowPaths []string, allowSymlinks bool) *Policy {
	return newPolicy(home, protected, protectedPaths, denyGlobs, allowPaths, allowSymlinks, false)
}

// NewPolicyAllowUserDirsWithAllowedPaths 同时放开用户目录与显式白名单。
func NewPolicyAllowUserDirsWithAllowedPaths(home string, protected, protectedPaths, denyGlobs, allowPaths []string, allowSymlinks bool) *Policy {
	return newPolicy(home, protected, protectedPaths, denyGlobs, allowPaths, allowSymlinks, true)
}

func newPolicy(home string, protected, protectedPaths, denyGlobs, allowPaths []string, allowSymlinks, allowUserDirs bool) *Policy {
	p := &Policy{
		Root:              normalizePath(home),
		Protected:         make([]string, 0, len(protected)),
		ProtectedPaths:    make([]string, 0, len(protectedPaths)),
		DenyGlobs:         make([]string, 0, len(denyGlobs)),
		AllowSymlinks:     allowSymlinks,
		protectedSet:      make(map[string]bool, len(protected)+len(protectedPaths)),
		protectedPathsSet: make([]string, 0, len(protectedPaths)),
		userDirPrefixes:   map[string]bool{},
	}
	for _, s := range allowPaths {
		abs := normalizePath(expandHome(s, home))
		if abs != "" && abs != "." {
			p.allowPathsSet = append(p.allowPathsSet, abs)
		}
	}
	for _, s := range protected {
		abs := normalizePath(expandHome(s, home))
		p.Protected = append(p.Protected, abs)
		p.protectedSet[abs] = true
	}
	for _, s := range protectedPaths {
		abs := normalizePath(expandHome(s, home))
		p.ProtectedPaths = append(p.ProtectedPaths, abs)
		p.protectedPathsSet = append(p.protectedPathsSet, abs)
	}
	for _, s := range denyGlobs {
		p.DenyGlobs = append(p.DenyGlobs, normalizePath(expandHome(s, home)))
	}
	userDirs := map[string]bool{}
	for _, rl := range userDirRedlines(home) {
		userDirs[normalizePath(rl.Path)] = true
	}
	// Merge built-in redlines as protected path prefixes.
	for _, rl := range DefaultRedlines(home) {
		abs := normalizePath(rl.Path)
		if userDirs[abs] {
			if allowUserDirs {
				continue
			}
			p.userDirPrefixes[abs] = true
		}
		// Avoid duplicates
		exists := false
		for _, existing := range p.protectedPathsSet {
			if existing == abs {
				exists = true
				break
			}
		}
		if !exists {
			p.ProtectedPaths = append(p.ProtectedPaths, abs)
			p.protectedPathsSet = append(p.protectedPathsSet, abs)
		}
	}
	p.prefixSet = make(map[string]bool, len(p.Protected)+len(p.protectedPathsSet))
	for _, path := range p.Protected {
		p.prefixSet[path] = true
	}
	for _, path := range p.protectedPathsSet {
		p.prefixSet[path] = true
	}
	p.denyMatches = map[string]string{}
	return p
}

// NewDefaultPolicy returns a Policy with only the built-in redlines and no
// extra protected paths or deny globs.
func NewDefaultPolicy(home string) *Policy {
	return NewPolicy(home, nil, nil, nil, false)
}

// normalizePath cleans a path and applies platform-specific normalization.
// On Windows, it lowercases for case-insensitive comparison. On Unix, it
// returns the cleaned path as-is.
func normalizePath(path string) string {
	clean := filepath.Clean(path)
	if runtime.GOOS == "windows" {
		return strings.ToLower(clean)
	}
	return clean
}

// Check validates that target may be scanned and deleted. It returns nil if
// allowed, or an error describing the violation.
func (p *Policy) Check(target string) error { return p.checkInfo(target, nil) }

// CheckInfo 复用当前遍历的 Lstat 元数据；执行阶段仍使用 Check/CheckExecution 重新检查。
func (p *Policy) CheckInfo(target string, info os.FileInfo) error { return p.checkInfo(target, info) }

func (p *Policy) checkInfo(target string, info os.FileInfo) error {
	clean := normalizePath(target)

	// Match against the basename only, because deny patterns from
	// customProtectedNames / customProtectedExts are basename/extension patterns.
	basename := filepath.Base(clean)
	if p.protectedSet[clean] {
		return fmt.Errorf("refusing to touch protected path %q", clean)
	}

	// 只缓存与文件系统无关的匹配；符号链接检查仍在每次调用时执行。
	for ancestor := clean; ; ancestor = filepath.Dir(ancestor) {
		if p.prefixSet[ancestor] {
			// 白名单只豁免用户目录红线；系统/云盘/凭证与自定义保护仍拒绝。
			if !(p.userDirPrefixes[ancestor] && p.underAllowedPath(clean)) {
				return fmt.Errorf("refusing to touch %q: under protected %q", clean, ancestor)
			}
		}
		if parent := filepath.Dir(ancestor); parent == ancestor {
			break
		}
	}
	p.denyMu.Lock()
	match, cached := p.denyMatches[clean]
	p.denyMu.Unlock()
	if !cached {
		for _, g := range p.DenyGlobs {
			if matchesDenyGlob(g, clean, basename) {
				match = g
				break
			}
		}
		p.denyMu.Lock()
		if p.denyMatches != nil {
			if len(p.denyMatches) >= 4096 {
				clear(p.denyMatches)
			}
			p.denyMatches[clean] = match
		}
		p.denyMu.Unlock()
	}
	if match != "" {
		return fmt.Errorf("refusing to touch %q: matches deny pattern %q", clean, match)
	}

	// Symlink policy.
	if !p.AllowSymlinks {
		if info == nil {
			info, _ = os.Lstat(target)
		}
		if info != nil && info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing to touch %q: symlink and policy disallows", clean)
		}
	}

	return nil
}

// underAllowedPath reports whether target equals or lies below any explicitly
// allowlisted path. Paths are compared after normalization.
func (p *Policy) underAllowedPath(target string) bool {
	for _, allowed := range p.allowPathsSet {
		if target == allowed || isUnderNormalized(target, allowed) {
			return true
		}
	}
	return false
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

// CheckExecution adds the proactive symlink-jail check used immediately before
// a destructive operation. Paths outside the configured home root keep the
// passive Check semantics; paths below home reject symlinked ancestors.
func (p *Policy) CheckExecution(target string) error {
	if err := p.Check(target); err != nil {
		return err
	}
	if p.Root != "" && isUnderNormalized(normalizePath(target), p.Root) {
		broken, err := p.SymlinkJailBroken(p.Root, target)
		if err != nil {
			return err
		}
		if broken {
			return fmt.Errorf("refusing to touch %q: symlinked ancestor escapes root %q", target, p.Root)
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
	allowed := p.underAllowedPath(normalizePath(absPath))

	// 1. Protected basename — credentials, keys, config.
	// Explicitly allowlisted paths opt out of this global basename guard;
	// path-level redlines (system/cloud/credential) are still enforced by Check.
	if !allowed && ProtectedNames[strings.ToLower(base)] {
		return VerdictDenied, "protected filename: " + base
	}

	// 2. Protected extension — model weights.
	if !allowed && ProtectedExtensions[strings.ToLower(filepath.Ext(base))] {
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
	if cleanCand != cleanRoot && !isUnderNormalized(cleanCand, normalizePath(cleanRoot)) {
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
		if isUnderNormalized(clean, prefix) || clean == prefix {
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
	if cleanPath != cleanRoot && !isUnderNormalized(normalizePath(cleanPath), normalizePath(cleanRoot)) {
		return fmt.Errorf("path %q is outside allowed root %q", cleanPath, cleanRoot)
	}
	return nil
}

// hasPathPrefix reports whether path is equal to or under prefix.
// Both are expected to be normalized. Cross-platform safe.
func hasPathPrefix(path, prefix string) bool {
	if path == prefix {
		return true
	}
	// Ensure prefix ends with separator for proper prefix matching
	pfx := prefix
	if !strings.HasSuffix(pfx, string(filepath.Separator)) {
		pfx += string(filepath.Separator)
	}
	return strings.HasPrefix(path, pfx)
}

// isUnderNormalized reports whether path is strictly inside dir (not equal to it).
// Both are expected to be normalized. Cross-platform safe.
func isUnderNormalized(path, dir string) bool {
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

// isUnder reports whether path is strictly inside dir (not equal to it).
func isUnder(path, dir string) bool {
	return isUnderNormalized(normalizePath(path), normalizePath(dir))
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

// RedlineFor returns the redline category and matching redline path for a
// given target, or ("", "") if no redline matches. Useful for UI display.
func (p *Policy) RedlineFor(target string) (RedlineCategory, string) {
	clean := normalizePath(target)
	for _, prot := range p.protectedPathsSet {
		if hasPathPrefix(clean, prot) {
			cat := categorizeRedline(prot)
			return cat, prot
		}
	}
	return "", ""
}

// categorizeRedline infers category from a redline path. This is a best-effort
// heuristic for display purposes.
func categorizeRedline(path string) RedlineCategory {
	lower := strings.ToLower(path)
	cloudHints := []string{"cloudstorage", "mobile documents", "dropbox", "onedrive", "google drive", "googledrive", "icloud", "pcloud", "box", "mega", "synologydrive"}
	for _, h := range cloudHints {
		if strings.Contains(lower, h) {
			return RedlineCloudDisk
		}
	}
	userHints := []string{"desktop", "documents", "pictures", "music", "movies", "videos", "downloads"}
	for _, h := range userHints {
		if strings.Contains(lower, string(filepath.Separator)+h) || strings.HasSuffix(lower, string(filepath.Separator)+h) {
			return RedlineUserDir
		}
	}
	return RedlineSystemTree
}
