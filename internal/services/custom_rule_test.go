package services

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HanoCode/CachePal/internal/core/rule"
)

func TestAppendCustomRuleCreatesAndAppends(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rules", "custom.toml")
	first := rule.Rule{
		ID: "custom-one", Name: "One", Risk: rule.RiskSafe, Kind: rule.KindOther,
		Category: "other", Mode: rule.PathModeContents, Paths: []string{"/tmp/one"},
	}
	if err := appendCustomRule(path, first); err != nil {
		t.Fatal(err)
	}
	second := rule.Rule{
		ID: "custom-two", Name: "Two", Risk: rule.RiskConfirm, Kind: rule.KindOther,
		Category: "other", Mode: rule.PathModeWhole, Paths: []string{"/tmp/two"},
	}
	if err := appendCustomRule(path, second); err != nil {
		t.Fatal(err)
	}

	reg, err := rule.LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(reg.Rules) != 2 {
		t.Fatalf("got %d rules, want 2", len(reg.Rules))
	}
	if reg.Rules[0].ID != first.ID || reg.Rules[1].ID != second.ID {
		t.Fatalf("rules not appended in order: %+v", reg.Rules)
	}
}

func TestAppendCustomRuleRejectsDuplicateID(t *testing.T) {
	path := filepath.Join(t.TempDir(), "custom.toml")
	ru := rule.Rule{
		ID: "custom-duplicate", Name: "Duplicate", Risk: rule.RiskSafe, Kind: rule.KindOther,
		Category: "other", Mode: rule.PathModeContents, Paths: []string{"/tmp/duplicate"},
	}
	if err := appendCustomRule(path, ru); err != nil {
		t.Fatal(err)
	}
	if err := appendCustomRule(path, ru); err == nil || !strings.Contains(err.Error(), "已存在") {
		t.Fatalf("duplicate ID should be rejected, got %v", err)
	}
}

func TestAppendCustomRuleKeepsBrokenFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "custom.toml")
	broken := []byte("version = [")
	if err := os.WriteFile(path, broken, 0o644); err != nil {
		t.Fatal(err)
	}
	ru := rule.Rule{
		ID: "custom-broken", Name: "Broken", Risk: rule.RiskSafe, Kind: rule.KindOther,
		Category: "other", Mode: rule.PathModeContents, Paths: []string{"/tmp/broken"},
	}
	if err := appendCustomRule(path, ru); err == nil {
		t.Fatal("broken file should be rejected")
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(broken) {
		t.Fatal("broken file was overwritten")
	}
}

func TestCreateCustomRuleWritesFixedFile(t *testing.T) {
	dir := t.TempDir()
	ss := &SettingsService{path: filepath.Join(t.TempDir(), "settings.json")}
	st := ss.DefaultSettings()
	st.CustomRulesDir = dir
	if msg := ss.SaveSettings(st); msg != "" {
		t.Fatalf("SaveSettings: %s", msg)
	}
	ts := &TaskService{Settings: ss}
	msg := ts.CreateCustomRule(CustomRuleCreateDTO{
		Name: "My Cache", Impact: "test cache", Category: "other", Risk: "safe",
		Mode: "contents", Paths: []string{"/tmp/my-cache", " "},
	})
	if msg != "" {
		t.Fatalf("CreateCustomRule: %s", msg)
	}

	reg, err := rule.LoadFile(filepath.Join(dir, customRulesFileName))
	if err != nil {
		t.Fatal(err)
	}
	if len(reg.Rules) != 1 {
		t.Fatalf("got %d rules, want 1", len(reg.Rules))
	}
	got := reg.Rules[0]
	if !strings.HasPrefix(got.ID, "custom-") || got.Name != "My Cache" || got.Mode != rule.PathModeContents {
		t.Fatalf("unexpected rule: %+v", got)
	}
	if len(got.Paths) != 1 || got.Paths[0] != "/tmp/my-cache" {
		t.Fatalf("paths not normalized: %+v", got.Paths)
	}

	found := false
	for _, r := range ts.ListRules() {
		if r.ID == got.ID {
			found = r.Source == "custom" && r.Name == "My Cache"
			break
		}
	}
	if !found {
		t.Fatal("new custom rule missing from ListRules")
	}
}
