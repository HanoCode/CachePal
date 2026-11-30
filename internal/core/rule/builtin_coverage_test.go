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
		if r.Risk.Selectable() {
			t.Errorf("%s 必须不可选", id)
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
		if g.Risk.Selectable() {
			t.Errorf("~/.cache 必须不可选")
		}
	}
	if !found {
		t.Errorf("缺少 ~/.cache 通用根规则")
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
		"~/.codex/sessions", "~/.codex/config.toml",
		"~/.claude/projects", "~/.claude/sessions",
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
