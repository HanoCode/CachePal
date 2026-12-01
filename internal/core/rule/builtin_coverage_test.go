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

// TestDockDiagnosticRules 验证 P0-4：Dock db 默认不勾且文案写明布局重置，
// iconcache 为 safe 且给出 killall Dock 重建提示。
func TestDockDiagnosticRules(t *testing.T) {
	reg, err := LoadBuiltin()
	if err != nil {
		t.Fatalf("LoadBuiltin: %v", err)
	}
	db := reg.FindRule("dock-layout-db")
	if db == nil || db.Risk != RiskConfirm || db.Category != "diagnostic" || db.Risk.DefaultSelected() ||
		!strings.Contains(db.Impact, "Launchpad 图标布局将重置") {
		t.Fatalf("dock-layout-db 应为 confirm/diagnostic/默认不勾且写明布局重置: %+v", db)
	}
	icon := reg.FindRule("dock-iconcache")
	if icon == nil || icon.Risk != RiskSafe || icon.Category != "diagnostic" ||
		!strings.Contains(icon.PostCleanHint, "killall Dock") {
		t.Fatalf("dock-iconcache 应为 safe/diagnostic 且给出 killall Dock: %+v", icon)
	}
}

// TestImpactMetadataOptional 验证 §2.2 结构化字段全部可选（缺省保持零值），
// 且带字段的 TOML 能被正确解析；内置 HF 规则必须携带 high/网络/共享口径。
func TestImpactMetadataOptional(t *testing.T) {
	plain, err := Load([]byte("version = 1\n[[rules]]\nid = \"p\"\nrisk = \"safe\"\npaths = [\"/tmp/p\"]\n"))
	if err != nil {
		t.Fatalf("Load plain: %v", err)
	}
	p := plain.FindRule("p")
	if p == nil || p.RebuildCost != "" || p.RebuildCostNote != "" || p.RequiresNetwork || p.Shared || p.AffectsLoginState || p.PostCleanHint != "" {
		t.Fatalf("缺省元数据应保持零值: %+v", p)
	}

	rich, err := Load([]byte(`version = 1
[[rules]]
id = "r"
risk = "measure_only"
rebuild_cost = "high"
rebuild_cost_note = "重新下载数 GB"
requires_network = true
shared = true
affects_login_state = true
post_clean_hint = "hf cache prune"
`))
	if err != nil {
		t.Fatalf("Load rich: %v", err)
	}
	r := rich.FindRule("r")
	if r == nil || r.RebuildCost != "high" || r.RebuildCostNote != "重新下载数 GB" || !r.RequiresNetwork || !r.Shared || !r.AffectsLoginState || r.PostCleanHint != "hf cache prune" {
		t.Fatalf("结构化元数据解析失败: %+v", r)
	}

	builtin, err := LoadBuiltin()
	if err != nil {
		t.Fatalf("LoadBuiltin: %v", err)
	}
	hf := builtin.FindRule("hf-hub-cache")
	if hf == nil || hf.RebuildCost != "high" || !hf.RequiresNetwork || !hf.Shared {
		t.Fatalf("hf-hub-cache 应携带 high/需联网/共享元数据: %+v", hf)
	}
}
