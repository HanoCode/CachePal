package rule

import "testing"

// TestRiskSelectable locks down the domain-level selection invariant: only
// protected/unknown/measure_only are structurally non-selectable. This is the
// constraint that stops any UI or CLI path from unlocking a protected target.
func TestRiskSelectable(t *testing.T) {
	cases := []struct {
		r    Risk
		want bool
	}{
		{RiskProtected, false},
		{RiskUnknown, false},
		{RiskMeasureOnly, false},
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

// TestNonSelectableRiskCannotRunCommands confirms the validator rejects a
// command on a structurally non-selectable rule — they are display/guidance
// only and must never enter the deletion pipeline.
func TestNonSelectableRiskCannotRunCommands(t *testing.T) {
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
		},
	}
	errs := reg.Validate()
	if len(errs) == 0 {
		t.Fatal("expected validation errors for commands on non-selectable risks")
	}
	seen := map[string]bool{}
	for _, e := range errs {
		seen[e.RuleID] = true
	}
	for _, id := range []string{"measure-only-cmd", "unknown-cmd"} {
		if !seen[id] {
			t.Errorf("rule %q with non-selectable risk + command was not rejected", id)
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
