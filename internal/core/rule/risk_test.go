package rule

import "testing"

// TestRiskSelectable locks down the domain-level selection invariant:
// protected/unknown are structurally non-selectable. measure_only is now
// selectable by user choice, with a second confirmation enforced in clean.
func TestRiskSelectable(t *testing.T) {
	cases := []struct {
		r    Risk
		want bool
	}{
		{RiskProtected, false},
		{RiskUnknown, false},
		{RiskMeasureOnly, true},
		{RiskSensitive, true},
		{RiskRegret, true},
		{RiskConfirm, true},
		{RiskSafe, true},
	}
	for _, c := range cases {
		if got := c.r.Selectable(); got != c.want {
			t.Errorf("Risk(%q).Selectable() = %v, want %v", c.r, got, c.want)
		}
	}
}

// TestRiskDefaultSelected confirms only RiskSafe is pre-selected. Everything
// else starts unchecked — the engine must never silently opt the user into
// deleting something they didn't ask for.
func TestRiskDefaultSelected(t *testing.T) {
	for _, r := range []Risk{RiskProtected, RiskSensitive, RiskRegret, RiskConfirm, RiskUnknown, RiskMeasureOnly} {
		if r.DefaultSelected() {
			t.Errorf("Risk(%q).DefaultSelected() = true, want false (only safe is pre-selected)", r)
		}
	}
	if !RiskSafe.DefaultSelected() {
		t.Error("RiskSafe.DefaultSelected() = false, want true")
	}
}

// TestMeasureOnlyNeedsSecondConfirm 锁定二次确认语义。
func TestMeasureOnlyNeedsSecondConfirm(t *testing.T) {
	if !RiskMeasureOnly.NeedsSecondConfirm() {
		t.Error("RiskMeasureOnly.NeedsSecondConfirm() = false, want true")
	}
	for _, r := range []Risk{RiskProtected, RiskSensitive, RiskRegret, RiskConfirm, RiskSafe, RiskUnknown} {
		if r.NeedsSecondConfirm() {
			t.Errorf("Risk(%q).NeedsSecondConfirm() = true, want false", r)
		}
	}
}

// TestRisksCannotRunAutomaticCommands confirms the validator rejects a command
// on protected/unknown/measure_only: those risks never run an automatic command
// (measure_only only shows its Guide for manual use).
func TestRisksCannotRunAutomaticCommands(t *testing.T) {
	reg := &Registry{
		Version: 1,
		Rules: []Rule{
			{
				ID: "measure-only-cmd", Name: "x", Risk: RiskMeasureOnly,
				Command: []string{"ollama", "rm"}, Paths: []string{"~/.ollama/models"},
			},
			{
				ID: "unknown-cmd", Name: "y", Risk: RiskUnknown,
				Command: []string{"rm"}, Paths: []string{"~/something"},
			},
			{
				ID: "protected-cmd", Name: "z", Risk: RiskProtected,
				Command: []string{"rm"}, Paths: []string{"~/secret"},
			},
		},
	}
	errs := reg.Validate()
	if len(errs) == 0 {
		t.Fatal("expected validation errors for commands on restricted risks")
	}
	seen := map[string]bool{}
	for _, e := range errs {
		seen[e.RuleID] = true
	}
	for _, id := range []string{"measure-only-cmd", "unknown-cmd", "protected-cmd"} {
		if !seen[id] {
			t.Errorf("rule %q with restricted risk + command was not rejected", id)
		}
	}
}

// TestValidRisksPassValidation confirms a rule using each selectable risk plus
// measure_only (no command) validates cleanly.
func TestValidRisksPassValidation(t *testing.T) {
	reg := &Registry{
		Version: 1,
		Rules: []Rule{
			{ID: "a", Name: "a", Risk: RiskSafe, Mode: PathModeContents, Paths: []string{"~/x"}},
			{ID: "b", Name: "b", Risk: RiskSensitive, Mode: PathModeContents, Paths: []string{"~/y"}},
			{ID: "c", Name: "c", Risk: RiskConfirm, Mode: PathModeWhole, Paths: []string{"~/z"}},
			{ID: "d", Name: "d", Risk: RiskMeasureOnly, Mode: PathModeContents, Paths: []string{"~/m"}},
		},
	}
	if errs := reg.Validate(); len(errs) > 0 {
		t.Fatalf("unexpected validation errors: %v", errs)
	}
}
