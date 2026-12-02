package services

import (
	"testing"

	"github.com/HanoCode/CachePal/internal/core/rule"
	"github.com/HanoCode/CachePal/internal/core/scan"
)

// TestFilterOptInRules verifies the user decision: deep agent coverage is
// OFF by default. Opt-in rules stay out of scans until agentDeepClean is on.
func TestFilterOptInRules(t *testing.T) {
	newReg := func() *rule.Registry {
		return &rule.Registry{Rules: []rule.Rule{
			{ID: "normal", Risk: rule.RiskSafe},
			{ID: "deep", Risk: rule.RiskSensitive, NeedsOptIn: true},
		}}
	}

	off := filterOptInRules(newReg(), &Settings{AgentDeepClean: false})
	if len(off.Rules) != 1 || off.Rules[0].ID != "normal" {
		t.Fatalf("default should hide opt-in rules, got %+v", off.Rules)
	}
	on := filterOptInRules(newReg(), &Settings{AgentDeepClean: true})
	if len(on.Rules) != 2 {
		t.Fatalf("agentDeepClean should include opt-in rules, got %+v", on.Rules)
	}
}

// TestSelectedCandidatesExpandsCohort verifies selecting a Codex session rule
// also selects its declared companion (session env snapshot) so both move to
// trash in one CleanupPlan and a single undo restores a consistent state.
func TestSelectedCandidatesExpandsCohort(t *testing.T) {
	home := t.TempDir()
	ts, _ := wiredTask(t, home, func(st *Settings) { st.AgentDeepClean = true })
	ts.lastPlan = &scan.Plan{Candidates: []scan.Candidate{
		{RuleID: "agent-codex-sessions", Risk: rule.RiskSensitive},
		{RuleID: "agent-codex-session-env", Risk: rule.RiskSensitive},
		{RuleID: "unrelated", Risk: rule.RiskSafe},
	}}

	got := ts.selectedCandidates([]string{"agent-codex-sessions"})
	if len(got) != 2 {
		t.Fatalf("cohort should expand to 2 candidates, got %d: %+v", len(got), got)
	}
	seen := map[string]bool{}
	for _, c := range got {
		seen[c.RuleID] = true
	}
	if !seen["agent-codex-sessions"] || !seen["agent-codex-session-env"] {
		t.Fatalf("cohort members missing: %+v", seen)
	}
	if seen["unrelated"] {
		t.Fatal("unrelated rule must not be selected")
	}
}
