package services

import (
	"log"
	"time"

	"github.com/HanoCode/CachePal/internal/core/rule"
	"github.com/HanoCode/CachePal/internal/core/rulestats"
	"github.com/HanoCode/CachePal/internal/core/scan"
)

// recordRuleStats folds one GUI scan into the local aggregate ledger.
// CLI/MCP ad-hoc scans deliberately do not feed this ledger: they use a
// different rule scope, so mixing them would make the rate meaningless.
func (t *TaskService) recordRuleStats(reg *rule.Registry, plan *scan.Plan, at time.Time) {
	if reg == nil || plan == nil {
		return
	}
	hits := make(map[string]rulestats.Hit, len(plan.Measured))
	for _, m := range plan.Measured {
		hits[m.RuleID] = rulestats.Hit{Name: m.Name, Bytes: m.Bytes, Items: m.Items}
	}
	if err := rulestats.Record(at, rulestats.EligibleIDs(reg), hits); err != nil {
		log.Println("record rule stats:", err)
	}
}

// RuleStats exposes the aggregate per-rule hit rates to the UI. Read-only.
func (t *TaskService) RuleStats() *rulestats.Report {
	return rulestats.Load()
}
