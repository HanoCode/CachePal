// Package rule defines CachePal's declarative cleanup rules and the loaders
// that read them from TOML.
//
// Rules describe WHAT to clean (paths, patterns, risk tier, applicability);
// internal/core/clean provides HOW (delete, trash, run official command).
// This separation lets new cleanup targets be added by dropping in a TOML
// file rather than changing Go code.
package rule

import (
	"embed"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/pelletier/go-toml/v2"

	"github.com/HanoCode/CachePal/internal/core/identity"
)

//go:embed rules/*.toml
var builtinFS embed.FS

// ValidationError lists every problem found in a registry so rule authors can
// fix them all at once instead of one error per run.
type ValidationError struct {
	RuleID string // empty for registry-level problems
	Field  string
	Msg    string
}

// Normalize 解析 TOML 并补全可安全推断的默认值，返回一个可直接通过 Validate
// 的注册表。只做「补默认值」，不放宽任何结构约束。
//
// 目前两条：注册表 version 缺失时补 1；纯路径规则（有 paths、无 command、
// 非 discover）省略 mode 时补成 contents。历史版本的自定义规则与规则包大量省略 mode，清理语义一直是
// 「清空目录内容、保留目录」，补默认值保持这一语义不变，同时让 Validate
// 的「mode 必填」约束对路径删除通道真正生效（在 clean 链路上补默认值等价于
// 让规则作者误以为会整目录删除，因此默认值只在这里补，不放宽校验）。
func Normalize(data []byte) (*Registry, error) {
	reg, err := Load(data)
	if err != nil {
		return nil, err
	}
	if reg.Version < 1 {
		reg.Version = 1
	}
	for i := range reg.Rules {
		r := &reg.Rules[i]
		if len(r.Paths) > 0 && !r.IsCommandBased() && !r.IsDiscovered() && r.Mode == "" {
			r.Mode = PathModeContents
		}
	}
	return reg, nil
}

func (e ValidationError) Error() string {
	if e.RuleID == "" {
		return fmt.Sprintf("registry: %s %s", e.Field, e.Msg)
	}
	return fmt.Sprintf("rule %q: %s %s", e.RuleID, e.Field, e.Msg)
}

// Load decodes a registry from a single TOML byte slice.
func Load(data []byte) (*Registry, error) {
	var reg Registry
	if err := toml.Unmarshal(data, &reg); err != nil {
		return nil, fmt.Errorf("parse rules: %w", err)
	}
	return &reg, nil
}

// registryFileCacheEntry 保存解析时的文件身份与不可变规则副本。
type registryFileCacheEntry struct {
	identity identity.FileIdentity
	reg      *Registry
}

var registryFileCache = struct {
	sync.Mutex
	entries map[string]registryFileCacheEntry
}{entries: map[string]registryFileCacheEntry{}}

// LoadFile 按路径、大小与修改时间复用解析结果；返回副本供调用方合并。
//
// 解析成功后立即执行 Validate：自定义规则目录与规则包都经由此函数加载，
// 若只在 Load 里解析不做校验，一个手写的 TOML 就能让 measure_only 携带
// command 或绕过 no_path_delete 的结构约束。校验失败一律返回错误，
// 调用方（loadRegistry / enabledRulePackRegistry）据此跳过该文件，
// 而不是把一条结构不合法的规则静默合并进删除闸门。
func LoadFile(path string) (*Registry, error) {
	registryFileCache.Lock()
	defer registryFileCache.Unlock()
	info, err := os.Stat(path)
	if err != nil {
		delete(registryFileCache.entries, path)
		return nil, err
	}
	if old, ok := registryFileCache.entries[path]; ok && old.identity == identity.FromInfo(info) {
		return cloneRegistry(old.reg), nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	reg, err := Normalize(data)
	if err != nil {
		delete(registryFileCache.entries, path)
		return nil, err
	}
	if errs := reg.Validate(); len(errs) > 0 {
		delete(registryFileCache.entries, path)
		// 全部错误拼进 message，便于用户一次性修完。
		msgs := make([]string, 0, len(errs))
		for _, e := range errs {
			msgs = append(msgs, e.Error())
		}
		return nil, fmt.Errorf("规则校验失败（%s）: %s", filepath.Base(path), strings.Join(msgs, "; "))
	}
	after, err := os.Stat(path)
	if err == nil && os.SameFile(info, after) && after.Size() == info.Size() && after.ModTime().Equal(info.ModTime()) {
		if len(registryFileCache.entries) >= 256 {
			clear(registryFileCache.entries)
		}
		registryFileCache.entries[path] = registryFileCacheEntry{identity.FromInfo(info), reg}
	}
	return cloneRegistry(reg), nil
}

var builtinRegistry = sync.OnceValues(loadBuiltin)

// LoadBuiltin merges every embedded rules/*.toml into a single Registry.
// Each file is a partial registry — typically one tool per file. Shared
// global config (version, protected, large_scan) lives in _shared.toml.
func LoadBuiltin() (*Registry, error) {
	reg, err := builtinRegistry()
	if err != nil {
		return nil, err
	}
	return cloneRegistry(reg), nil
}

func loadBuiltin() (*Registry, error) {
	var merged Registry
	entries, err := builtinFS.ReadDir("rules")
	if err != nil {
		return nil, fmt.Errorf("read builtin rules: %w", err)
	}

	// Read files in name order so _shared.toml (underscore sorts first) is
	// merged before tool files — version and large_scan come from it.
	var names []string
	for _, e := range entries {
		if !e.IsDir() && filepath.Ext(e.Name()) == ".toml" {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)

	for _, name := range names {
		data, err := builtinFS.ReadFile("rules/" + name)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", name, err)
		}
		var partial Registry
		if err := toml.Unmarshal(data, &partial); err != nil {
			return nil, fmt.Errorf("parse %s: %w", name, err)
		}
		merge(&merged, &partial)
	}
	return &merged, nil
}

// merge folds a partial registry into the accumulator. Rules are appended;
// protected, protected paths and generic are deduplicated; version and
// large_scan are taken from whichever file defines them (later files do not
// overwrite an earlier non-zero value, so _shared.toml wins).
func merge(dst, src *Registry) {
	dst.Rules = append(dst.Rules, src.Rules...)

	protectedSeen := map[string]bool{}
	for _, p := range dst.Protected {
		protectedSeen[p] = true
	}
	for _, p := range src.Protected {
		if !protectedSeen[p] {
			protectedSeen[p] = true
			dst.Protected = append(dst.Protected, p)
		}
	}

	protectedPathsSeen := map[string]bool{}
	for _, p := range dst.ProtectedPaths {
		protectedPathsSeen[p] = true
	}
	for _, p := range src.ProtectedPaths {
		if !protectedPathsSeen[p] {
			protectedPathsSeen[p] = true
			dst.ProtectedPaths = append(dst.ProtectedPaths, p)
		}
	}

	genericSeen := map[string]bool{}
	for _, g := range dst.Generic {
		genericSeen[g.Root] = true
	}
	for _, g := range src.Generic {
		if !genericSeen[g.Root] {
			genericSeen[g.Root] = true
			dst.Generic = append(dst.Generic, g)
		}
	}

	if src.Version > 0 {
		dst.Version = src.Version
	}
	if src.LargeScan.FileMinMB > 0 || src.LargeScan.DirMinMB > 0 || len(src.LargeScan.DirRoots) > 0 {
		dst.LargeScan = src.LargeScan
	}
}

// Validate checks a registry for structural and semantic problems. It
// accumulates all errors rather than stopping at the first, so a rule file
// can be corrected in one pass.
func (r Registry) Validate() []ValidationError {
	var errs []ValidationError
	seen := map[string]bool{}

	if r.Version < 1 {
		errs = append(errs, ValidationError{Field: "version", Msg: "must be >= 1"})
	}

	for i := range r.Rules {
		ru := &r.Rules[i]
		if ru.ID == "" {
			errs = append(errs, ValidationError{Field: "id", Msg: "is required"})
			continue
		}
		if seen[ru.ID] {
			errs = append(errs, ValidationError{RuleID: ru.ID, Field: "id", Msg: "is duplicated"})
		}
		seen[ru.ID] = true

		if ru.Name == "" {
			errs = append(errs, ValidationError{RuleID: ru.ID, Field: "name", Msg: "is required"})
		}
		switch ru.Risk {
		case RiskProtected, RiskSensitive, RiskRegret, RiskConfirm, RiskSafe,
			RiskUnknown, RiskMeasureOnly:
			// valid
		default:
			errs = append(errs, ValidationError{RuleID: ru.ID, Field: "risk", Msg: fmt.Sprintf("must be one of %q, %q, %q, %q, %q, %q, %q",
				RiskProtected, RiskSensitive, RiskRegret, RiskConfirm, RiskSafe, RiskUnknown, RiskMeasureOnly)})
		}

		// A rule must have either paths (path-based) or command (command-based).
		// Paths may accompany a command (used only for size measurement), but
		// "mode" is required only for pure path-based rules.
		hasPaths := len(ru.Paths) > 0
		hasCommand := ru.IsCommandBased()
		hasDiscover := ru.IsDiscovered()
		if !hasPaths && !hasCommand && !hasDiscover {
			errs = append(errs, ValidationError{RuleID: ru.ID, Field: "paths/command", Msg: "at least one is required"})
		}
		if hasDiscover {
			// 发现式规则必须同时给出搜索根、标记文件与子目录；且不能与 paths/command 混用。
			if len(ru.DiscoverRoots) == 0 || ru.DiscoverMarker == "" || ru.DiscoverSubdir == "" {
				errs = append(errs, ValidationError{RuleID: ru.ID, Field: "discover", Msg: "requires discover_roots, discover_marker and discover_subdir"})
			}
			if hasPaths || hasCommand {
				errs = append(errs, ValidationError{RuleID: ru.ID, Field: "discover", Msg: "cannot be combined with paths or command"})
			}
		}
		if (hasPaths || hasDiscover) && !hasCommand && ru.Mode == "" {
			errs = append(errs, ValidationError{RuleID: ru.ID, Field: "mode", Msg: "is required for path-based rules"})
		}
		if hasPaths && ru.Mode != "" && ru.Mode != PathModeContents && ru.Mode != PathModeWhole && ru.Mode != PathModeGlob {
			errs = append(errs, ValidationError{RuleID: ru.ID, Field: "mode", Msg: fmt.Sprintf("must be one of %q, %q, %q", PathModeContents, PathModeWhole, PathModeGlob)})
		}

		// Command-based rules must not interpolate shell strings; require a
		// bare argv array whose first element is an absolute or resolvable
		// binary name (no shell metacharacters anywhere in the argv).
		for _, a := range ru.Command {
			if !safeArgvElement(a) {
				errs = append(errs, ValidationError{RuleID: ru.ID, Field: "command", Msg: fmt.Sprintf("element %q contains shell metacharacters", a)})
			}
		}

		// 展示用官方命令（guide）同样不经 shell，逐元素校验，与 command 使用同一规则。
		for _, a := range ru.Guide {
			if !safeArgvElement(a) {
				errs = append(errs, ValidationError{RuleID: ru.ID, Field: "guide", Msg: fmt.Sprintf("element %q contains shell metacharacters", a)})
			}
		}

		// Protected/unknown/measure_only are display-or-guidance-only for
		// automatic commands: a command there is a rule-authoring error.
		// measure_only is selectable by user choice, but still never runs a
		// command — only its Guide is shown for manual use.
		if !ru.Risk.AllowsCommand() && hasCommand {
			errs = append(errs, ValidationError{RuleID: ru.ID, Field: "command", Msg: fmt.Sprintf("%q-risk rules cannot run commands (they are never selected for cleanup)", ru.Risk)})
		}
		// no_path_delete rules must be measure_only + Guide; otherwise a
		// rule author could accidentally create a non-cleanable item that
		// still looks like a normal deletion target in the UI.
		if ru.NoPathDelete && (ru.Risk != RiskMeasureOnly || len(ru.Guide) == 0) {
			errs = append(errs, ValidationError{RuleID: ru.ID, Field: "no_path_delete", Msg: "requires measure_only risk and a non-empty guide"})
		}
	}

	return errs
}

// safeArgvElement rejects shell metacharacters so a rule can never smuggle in
// a shell string, even if validation is bypassed.
func safeArgvElement(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		switch c {
		case ';', '&', '|', '`', '$', '(', ')', '<', '>', '\n', '\r', '\\', '"', '\'', '*', '?', '[', ']', '{', '}', '!', '#':
			return false
		}
	}
	return true
}
