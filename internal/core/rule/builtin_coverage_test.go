package rule

import (
	"strings"
	"testing"
)

// TestBuiltinRulesStillValidateAfterCoverageExpansion 确认新增的 TOML 规则整体仍通过内置校验。
func TestBuiltinRulesStillValidateAfterCoverageExpansion(t *testing.T) {
	reg, err := LoadBuiltin()
	if err != nil {
		t.Fatalf("LoadBuiltin: %v", err)
	}
	if errs := reg.Validate(); len(errs) > 0 {
		t.Fatalf("内置规则校验失败: %v", errs)
	}
}

// TestModelLayerIsMeasureOnly 模型权重层必须只测量：不可选、不带删除命令。
func TestModelLayerIsMeasureOnly(t *testing.T) {
	reg, err := LoadBuiltin()
	if err != nil {
		t.Fatalf("LoadBuiltin: %v", err)
	}
	ids := []string{
		"hf-hub-cache", "lmstudio-models", "llamacpp-models",
		"omlx-models", "torch-hub-cache", "whisper-cache", "maven-repo",
	}
	for _, id := range ids {
		r := reg.FindRule(id)
		if r == nil {
			t.Errorf("缺少规则 %s", id)
			continue
		}
		if r.Risk != RiskMeasureOnly {
			t.Errorf("%s risk = %q, want measure_only", id, r.Risk)
		}
		if !r.Risk.AllowsCommand() {
			// measure_only：只允许展示用 Guide，不允许自动删除命令
		}
		if r.IsCommandBased() {
			t.Errorf("%s 不得带删除命令", id)
		}
	}
}

// TestXDGCacheRootIsMeasureOnly 通用 ~/.cache 根混有应用数据与运行时，必须只测量、不可选。
func TestXDGCacheRootIsMeasureOnly(t *testing.T) {
	reg, err := LoadBuiltin()
	if err != nil {
		t.Fatalf("LoadBuiltin: %v", err)
	}
	found := false
	for _, g := range reg.Generic {
		if g.Root != "~/.cache" {
			continue
		}
		found = true
		if g.Risk != RiskMeasureOnly {
			t.Errorf("~/.cache risk = %q, want measure_only", g.Risk)
		}
		if !g.Risk.AllowsCommand() {
			// measure_only：只允许展示用 Guide
		}
	}
	if !found {
		t.Errorf("缺少 ~/.cache 通用根规则")
	}
}

// TestProjectNodeCachesUseMarkerRelativeSubdir node_modules 内的缓存由 package.json 所在目录直接定位，
// 必须为 confirm（整目录删除，默认不勾选）。
func TestProjectNodeCachesUseMarkerRelativeSubdir(t *testing.T) {
	reg, err := LoadBuiltin()
	if err != nil {
		t.Fatalf("LoadBuiltin: %v", err)
	}
	want := map[string]string{
		"proj-node-modules-cache": "node_modules/.cache",
		"proj-vite-cache":         "node_modules/.vite",
	}
	for id, sub := range want {
		r := reg.FindRule(id)
		if r == nil {
			t.Errorf("缺少规则 %s", id)
			continue
		}
		if r.DiscoverSubdir != sub {
			t.Errorf("%s discover_subdir = %q, want %q", id, r.DiscoverSubdir, sub)
		}
		if r.Risk != RiskConfirm {
			t.Errorf("%s risk = %q, want confirm", id, r.Risk)
		}
	}
}

// TestCursorRuleExcludesStateStores Cursor 规则只能指向缓存子目录，绝不包含登录态与会话存储。
func TestCursorRuleExcludesStateStores(t *testing.T) {
	reg, err := LoadBuiltin()
	if err != nil {
		t.Fatalf("LoadBuiltin: %v", err)
	}
	r := reg.FindRule("cursor-cache-darwin")
	if r == nil {
		t.Fatalf("缺少规则 cursor-cache-darwin")
	}
	banned := []string{"IndexedDB", "Local Storage", "Session Storage", "Cookies", "User", "WebStorage", "Backups", "AgentStores"}
	for _, p := range r.Paths {
		for _, b := range banned {
			if strings.Contains(p+"/", "/"+b+"/") {
				t.Errorf("cursor-cache-darwin 不得包含状态存储 %s（路径 %s）", b, p)
			}
		}
	}
}

// TestNewPathsNotUnderProtectedDirs 新增路径不得落在受保护目录之下，否则整条规则会在扫描时被拒收。
func TestNewPathsNotUnderProtectedDirs(t *testing.T) {
	reg, err := LoadBuiltin()
	if err != nil {
		t.Fatalf("LoadBuiltin: %v", err)
	}
	protectedDirs := []string{
		"~/.ssh", "~/.gnupg", "~/.config",
		"~/Library/Mail", "~/Library/Messages", "~/Library/Keychains",
		"~/Library/Application Support/AddressBook",
		"~/.codex/config.toml", "~/.codex/archived_sessions",
		"~/.claude/settings.json", "~/.claude/keybindings.json",
	}
	for _, r := range reg.Rules {
		for _, p := range r.Paths {
			for _, d := range protectedDirs {
				if p == d || strings.HasPrefix(p, d+"/") {
					t.Errorf("规则 %s 的路径 %s 落在受保护目录 %s 之下", r.ID, p, d)
				}
			}
		}
	}
}
