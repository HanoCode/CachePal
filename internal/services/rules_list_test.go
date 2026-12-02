package services

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/HanoCode/CachePal/internal/core/rule"
)

// TestListRulesMarksSource 验证规则商店能区分内置规则与自定义目录规则。
func TestListRulesMarksSource(t *testing.T) {
	dir := t.TempDir()
	custom := `version = 1

[[rules]]
id = "custom:source-test"
name = "Source Test Rule"
risk = "safe"
paths = ["/tmp/cachepal-source-test"]
`
	if err := os.WriteFile(filepath.Join(dir, "custom.toml"), []byte(custom), 0o644); err != nil {
		t.Fatal(err)
	}

	ss := &SettingsService{path: filepath.Join(t.TempDir(), "settings.json")}
	st := ss.DefaultSettings()
	st.CustomRulesDir = dir
	if msg := ss.SaveSettings(st); msg != "" {
		t.Fatalf("SaveSettings: %s", msg)
	}

	list := (&TaskService{Settings: ss}).ListRules()
	var builtin, customRule bool
	for _, r := range list {
		switch r.Source {
		case "builtin":
			builtin = true
		case "custom":
			customRule = true
			if r.ID != "custom:source-test" {
				t.Errorf("unexpected custom rule: %s", r.ID)
			}
		default:
			t.Errorf("rule %s has empty source", r.ID)
		}
	}
	if !builtin || !customRule {
		t.Fatalf("source coverage: builtin=%v custom=%v", builtin, customRule)
	}
}

// TestBuiltinRuleOverrideLifecycle 验证内置规则覆盖需显式开启、开启后生效、关闭后失效、重置后清除。
func TestBuiltinRuleOverrideLifecycle(t *testing.T) {
	reg, err := rule.LoadBuiltin()
	if err != nil {
		t.Fatal(err)
	}
	var target rule.Rule
	for _, r := range reg.Rules {
		if len(r.Paths) > 0 && !r.NeedsOptIn && string(r.Risk) != string(rule.RiskProtected) {
			target = r
			break
		}
	}
	if target.ID == "" {
		t.Fatal("no builtin path rule available")
	}

	ss := &SettingsService{path: filepath.Join(t.TempDir(), "settings.json")}
	st := ss.DefaultSettings()
	st.CustomRulesDir = t.TempDir()
	st.AllowBuiltinRuleEdit = false
	if msg := ss.SaveSettings(st); msg != "" {
		t.Fatalf("SaveSettings: %s", msg)
	}
	ts := &TaskService{Settings: ss}
	edit := RuleEditDTO{
		ID:       target.ID,
		Name:     "Edited Rule",
		Impact:   "edited impact",
		Category: target.EffectiveCategory(),
		Risk:     string(target.Risk),
		Paths:    []string{"/tmp/cachepal-edited-rule"},
	}

	if msg := ts.SaveBuiltinRuleEdit(edit); msg == "" {
		t.Fatal("disabled switch should reject builtin rule edit")
	}
	st.AllowBuiltinRuleEdit = true
	if msg := ss.SaveSettings(st); msg != "" {
		t.Fatalf("SaveSettings: %s", msg)
	}
	if msg := ts.SaveBuiltinRuleEdit(edit); msg != "" {
		t.Fatalf("SaveBuiltinRuleEdit: %s", msg)
	}

	find := func() RuleDTO {
		t.Helper()
		for _, r := range ts.ListRules() {
			if r.ID == target.ID {
				return r
			}
		}
		t.Fatalf("rule %s disappeared", target.ID)
		return RuleDTO{}
	}
	if got := find(); got.Name != edit.Name || got.Source != "builtin" || !got.Modified {
		t.Fatalf("override not applied: %+v", got)
	}

	st.AllowBuiltinRuleEdit = false
	if msg := ss.SaveSettings(st); msg != "" {
		t.Fatalf("SaveSettings: %s", msg)
	}
	if got := find(); got.Name != target.Name || !got.Modified {
		t.Fatalf("disabled override should fall back to builtin: %+v", got)
	}

	if msg := ts.ResetBuiltinRuleEdit(target.ID); msg != "" {
		t.Fatalf("ResetBuiltinRuleEdit: %s", msg)
	}
	st.AllowBuiltinRuleEdit = true
	if msg := ss.SaveSettings(st); msg != "" {
		t.Fatalf("SaveSettings: %s", msg)
	}
	if got := find(); got.Name != target.Name || got.Modified {
		t.Fatalf("reset should remove override: %+v", got)
	}
}
