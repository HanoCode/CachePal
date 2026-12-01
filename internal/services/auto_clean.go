package services

import (
	"context"
	"strings"
	"time"

	"github.com/HanoCode/CachePal/internal/core/clean"
	"github.com/HanoCode/CachePal/internal/core/gate"
	"github.com/HanoCode/CachePal/internal/core/rule"
	"github.com/HanoCode/CachePal/internal/core/scan"
	"github.com/HanoCode/CachePal/internal/policy"
)

// autoCleanCheckEvery is how often the scheduler wakes to check whether the
// configured wall-clock time has passed. Actual frequency is governed by the
// autoCleanSchedule setting; autoClean defaults to false.
const autoCleanCheckEvery = time.Minute

// autoCleanLoop runs scheduled cleanup with deliberately conservative rules:
// RiskSafe only, ignore-list respected, always trash (never permanent),
// performance gate and reference check still apply, and a running owner
// process vetoes its rules. Failures are recorded, never retried in a loop.
func (t *TaskService) autoCleanLoop(ctx context.Context) {
	ticker := time.NewTicker(autoCleanCheckEvery)
	defer ticker.Stop()
	lastRunDay := ""
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		st := t.settings()
		if st == nil || !st.AutoClean {
			continue
		}
		if st.AutoCleanRiskMax != "safe" {
			// Never allow more aggressive tiers through the scheduler.
			continue
		}
		// Daily gate on wall-clock time. lastRunDay prevents multiple runs in
		// the same minute window after a settings reload.
		now := time.Now()
		day := now.Format("2006-01-02")
		if day == lastRunDay || !timeReached(now.Format("15:04"), st.AutoCleanTime) {
			continue
		}
		if !scheduleDue(st.AutoCleanSchedule, now) {
			continue
		}
		lastRunDay = day
		t.runAutoClean(st)
	}
}

// timeReached reports whether current HH:MM is at or past the configured time.
func timeReached(current, at string) bool {
	if at == "" {
		return false
	}
	return current >= at
}

// scheduleDue limits runs by day-of-week / day-of-month / 3-day cadence.
func scheduleDue(schedule string, now time.Time) bool {
	switch schedule {
	case "daily", "every3days":
		n := autoScanInterval(schedule) / (24 * time.Hour)
		return int64(now.Unix()/(24*3600))%int64(n) == 0
	case "weekly":
		return now.Weekday() == time.Monday
	case "monthly":
		return now.Day() == 1
	default:
		return false
	}
}

// runAutoClean performs one scheduled pass. It never touches non-safe items.
func (t *TaskService) runAutoClean(st *Settings) {
	if st.PerfGate {
		r := gate.Check(gate.StageClean, gate.Config{
			Enabled: true, MinFreeGBClean: st.GateMinFreeGBClean,
			MaxLoad: st.GateMaxLoad, MinMemGB: st.GateMinMemGB,
		})
		if gate.Blocked(r) {
			t.emit(EventError, "自动清理已暂停："+strings.Join(r.Reasons, "；"))
			return
		}
	}
	reg, err := t.loadRegistry()
	if err != nil {
		t.emit(EventError, err.Error())
		return
	}
	reg = t.applySystemFilter(reg)
	reg = t.applyCategoryScope(reg)
	scanner := scan.New(reg, newPolicyFor(st), homeDir())
	if st.KeepRecentDays > 0 {
		scanner = scanner.WithMinAge(st.KeepRecentDays)
	}
	plan, err := scanner.Scan(t.ctx)
	if err != nil {
		t.emit(EventError, err.Error())
		return
	}

	ignored := map[string]bool{}
	for _, id := range st.IgnoredRuleIDs {
		ignored[id] = true
	}
	auth := policy.NewWithBudget(newPolicyFor(st), nil, policy.Budget{
		MaxItems: st.PolicyMaxItems, MaxBytes: int64(st.PolicyMaxBytesMB) << 20,
		MaxSensitive: st.PolicyMaxSensitive,
	})
	var cands []scan.Candidate
	for _, c := range plan.Candidates {
		if c.Risk != rule.RiskSafe || !c.Selectable() || ignored[c.RuleID] {
			continue
		}
		if c.Risk == rule.RiskSensitive {
			continue // defensive: safe tier only
		}
		cands = append(cands, c)
	}
	allowed, _ := auth.AuthorizeAll(cands, false)
	if len(allowed) == 0 {
		return
	}

	var moved int
	var freed int64
	// 崩溃恢复台账：定时清理同样登记，避免中途崩溃后已移动项无人知晓。
	taskID := newTaskID()
	t.startCleanJournal(taskID, allowed, clean.MethodTrash)
	for _, c := range allowed {
		// MethodTrash is forced regardless of defaultMethod.
		results := t.executor.Execute(t.ctx, []scan.Candidate{c}, false, clean.MethodTrash)
		for _, r := range results {
			t.checkpointCleanJournal(taskID, c.RuleID, c.Name, r.Moved)
			if r.Err != nil {
				t.emit(EventError, "自动清理跳过 "+c.RuleID+"："+r.Err.Error())
				continue
			}
			moved += len(r.Moved)
			freed += r.FreedBytes
		}
	}
	t.finishCleanJournal(taskID)
	if moved > 0 && st.NotifyOnComplete {
		notify(trText(langOf(st), "notify.autoScanTitle"),
			trText(langOf(st), "notify.autoCleanBody", notifySize(freed)))
	}
}
