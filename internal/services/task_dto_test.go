package services

import (
	"testing"

	"github.com/HanoCode/CachePal/internal/core/rule"
	"github.com/HanoCode/CachePal/internal/core/scan"
)

// TestRegenerabilityFor confirms the core Risk → frontend delete-risk axis
// mapping. This is the ONLY source of the UI's risk colouring, so it must be
// exhaustive and stable.
func TestRegenerabilityFor(t *testing.T) {
	cases := []struct {
		risk rule.Risk
		want Regenerability
	}{
		{rule.RiskSafe, Regenerable},
		{rule.RiskSensitive, Redownload},
		{rule.RiskRegret, Redownload},
		{rule.RiskConfirm, Destructive},
		{rule.RiskUnknown, Destructive},
		{rule.RiskProtected, Destructive},
		{rule.RiskMeasureOnly, Destructive},
	}
	for _, c := range cases {
		if got := regenerabilityFor(c.risk); got != c.want {
			t.Errorf("regenerabilityFor(%q) = %q, want %q", c.risk, got, c.want)
		}
	}
}

// TestRegenRankValIsMonotonic confirms the ranking used for worst-regenerability
// rollups is strictly increasing across the three axes.
func TestRegenRankValIsMonotonic(t *testing.T) {
	if !(regenRankVal(Regenerable) < regenRankVal(Redownload) &&
		regenRankVal(Redownload) < regenRankVal(Destructive)) {
		t.Error("regenRankVal is not strictly increasing regenerable<redownload<destructive")
	}
}

// TestToSummaryMapsRiskAndRegen confirms toSummary carries the core risk and the
// derived regenerability into every ItemDTO, and that safe items are the only
// ones counted toward reclaimable bytes.
func TestToSummaryMapsRiskAndRegen(t *testing.T) {
	plan := &scan.Plan{Candidates: []scan.Candidate{
		{RuleID: "safe", Name: "safe", Risk: rule.RiskSafe, Kind: rule.KindDepCache, SizeBytes: 100},
		{RuleID: "sens", Name: "sens", Risk: rule.RiskSensitive, Kind: rule.KindSession, SizeBytes: 200},
	}}
	sum := toSummary(plan, "2026-11-30T00:00:00")

	if len(sum.Sources) != 2 {
		t.Fatalf("sources = %d, want 2", len(sum.Sources))
	}
	byID := map[string]SourceDTO{}
	for _, s := range sum.Sources {
		byID[s.ID] = s
	}

	safe := byID["safe"].Items[0]
	if safe.Regenerability != string(Regenerable) {
		t.Errorf("safe item regenerability = %q, want regenerable", safe.Regenerability)
	}
	if safe.Kind != string(rule.KindDepCache) {
		t.Errorf("safe item kind = %q, want depcache", safe.Kind)
	}
	sens := byID["sens"].Items[0]
	if sens.Regenerability != string(Redownload) {
		t.Errorf("sensitive item regenerability = %q, want redownload", sens.Regenerability)
	}

	// Only the non-sensitive item counts as reclaimable.
	if sum.ReclaimableBytes != 100 {
		t.Errorf("reclaimable = %d, want 100 (sensitive excluded)", sum.ReclaimableBytes)
	}
}

// TestAgentsAggregatesByDataClass confirms Agents splits each candidate's bytes
// into the session/cache/model classes the Agents view charts.
func TestAgentsAggregatesByDataClass(t *testing.T) {
	svc := &TaskService{lastPlan: &scan.Plan{Candidates: []scan.Candidate{
		{RuleID: "sess", Name: "sess", Risk: rule.RiskSensitive, Kind: rule.KindSession, SizeBytes: 300},
		{RuleID: "cache", Name: "cache", Risk: rule.RiskSafe, Kind: rule.KindDepCache, SizeBytes: 500},
		{RuleID: "model", Name: "model", Risk: rule.RiskMeasureOnly, Kind: rule.KindModel, SizeBytes: 700},
	}}}

	agents := svc.Agents()
	if len(agents) != 3 {
		t.Fatalf("agents = %d, want 3", len(agents))
	}
	byID := map[string]AgentStatsDTO{}
	for _, a := range agents {
		byID[a.ID] = a
	}
	if byID["sess"].SessionBytes != 300 || byID["sess"].CacheBytes != 0 {
		t.Errorf("session agent split wrong: %+v", byID["sess"])
	}
	if byID["cache"].CacheBytes != 500 || byID["cache"].SessionBytes != 0 {
		t.Errorf("cache agent split wrong: %+v", byID["cache"])
	}
	if byID["model"].ModelBytes != 700 {
		t.Errorf("model agent split wrong: %+v", byID["model"])
	}
	if byID["cache"].TotalBytes != 500 {
		t.Errorf("total bytes wrong: %+v", byID["cache"])
	}
}

// TestAgentsWorstRegenerability confirms the agent-level worst-regenerability is
// the highest across its items, driving the row badge.
func TestAgentsWorstRegenerability(t *testing.T) {
	svc := &TaskService{lastPlan: &scan.Plan{Candidates: []scan.Candidate{
		// Two rules under one agent id: one safe, one sensitive.
		{RuleID: "agent-x", Name: "x", Risk: rule.RiskSafe, Kind: rule.KindDepCache, SizeBytes: 10},
		{RuleID: "agent-x", Name: "x", Risk: rule.RiskSensitive, Kind: rule.KindSession, SizeBytes: 20},
	}}}
	// Both candidates share RuleID "agent-x", so they roll up to one agent.
	agents := svc.Agents()
	if len(agents) != 1 {
		t.Fatalf("agents = %d, want 1 (same RuleID rolls up)", len(agents))
	}
	if agents[0].WorstReg != string(Redownload) {
		t.Errorf("worstReg = %q, want redownload (highest across items)", agents[0].WorstReg)
	}
}

// TestAgentsEmptyWithoutScan confirms Agents returns an empty slice (not nil /
// panic) before any scan has run.
func TestAgentsEmptyWithoutScan(t *testing.T) {
	svc := &TaskService{}
	if got := svc.Agents(); len(got) != 0 {
		t.Errorf("Agents before scan = %+v, want empty", got)
	}
}
