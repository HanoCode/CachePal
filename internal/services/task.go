package services

import (
	"context"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/HanoCode/CachePal/internal/core/clean"
	"github.com/HanoCode/CachePal/internal/core/guard"
	"github.com/HanoCode/CachePal/internal/core/rule"
	"github.com/HanoCode/CachePal/internal/core/safety"
	"github.com/HanoCode/CachePal/internal/core/scan"
	"github.com/HanoCode/CachePal/internal/core/trash"
)

// TaskService is the thin Wails binding layer over the core engine. It owns NO
// domain logic — it composes core/scan, core/clean, core/rule, core/safety and
// core/trash, and adapts their results to the DTOs the frontend renders. All
// risk semantics live in core; this layer never re-derives them.
type TaskService struct {
	ctx context.Context

	mu       sync.Mutex
	executor clean.Executor
	// guard 检测 agent 是否在运行，清理前否决归属规则。
	guard    *guard.Guard
	lastPlan *scan.Plan
	// taskRuns maps an undo token (task id) to the results of that clean run,
	// so Undo can reverse exactly one run.
	taskRuns map[string][]clean.Result
	history  []HistoryDTO
}

var _ interface {
	ServiceStartup(context.Context, application.ServiceOptions) error
} = (*TaskService)(nil)

// ServiceStartup wires the core engine. The trash backend decides whether
// cleanup is even offered (no trash → no delete, per the "offer nothing rather
// than hard-delete" rule in core).
func (t *TaskService) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	t.ctx = ctx
	bin := trash.New()
	// 进程守护在后台周期检测；清理时 Veto 会现查进程表，不依赖后台缓存放行。
	t.guard = guard.New(guard.Config{})
	t.guard.Start(ctx)
	t.executor = clean.NewLocalWithVetoer(newPolicy(), bin, t.guard)
	t.taskRuns = map[string][]clean.Result{}
	return nil
}

// newPolicy builds the safety policy from the builtin registry's protected
// list plus its own defaults. Symlinks are never followed (passive refusal).
func newPolicy() *safety.Policy {
	reg, err := rule.LoadBuiltin()
	if err != nil {
		// Fall back to an empty protected list; safety still enforces its
		// built-in protected-names/paths blocklists.
		return safety.NewPolicy(homeDir(), nil, nil, false)
	}
	return safety.NewPolicy(homeDir(), reg.Protected, nil, false)
}

// Task event names pushed to the frontend. Task-scoped payloads avoid
// cross-talk between concurrent runs (DESIGN.md §8).
const (
	EventScanProgress = "task:scan:progress"
	EventScanDone     = "task:scan:done"
	EventCleanItem    = "task:clean:item"
	EventCleanDone    = "task:clean:done"
	EventError        = "task:error"
)

func (t *TaskService) emit(name string, payload interface{}) {
	app := application.Get()
	if app == nil || t.ctx == nil {
		return
	}
	_ = app.Event.Emit(name, payload)
}

// Scan measures all cleanup candidates on the real filesystem via core/scan,
// streaming per-rule progress, and returns the dashboard summary.
func (t *TaskService) Scan() SummaryDTO {
	scannedAt := timeNow().Format("2006-01-02T15:04:05")

	reg, err := rule.LoadBuiltin()
	if err != nil {
		t.emit(EventError, err.Error())
		return SummaryDTO{}
	}
	policy := newPolicy()
	scanner := scan.New(reg, policy, homeDir())

	plan, err := scanner.Scan(t.ctx)
	if err != nil {
		t.emit(EventError, err.Error())
		return SummaryDTO{}
	}

	t.mu.Lock()
	t.lastPlan = plan
	t.mu.Unlock()

	summary := toSummary(plan, scannedAt)

	// Stream a lightweight progress tick per source so the UI can show which
	// tool is being measured (§6: stream, don't block on the return value).
	for _, s := range summary.Sources {
		t.emit(EventScanProgress, map[string]any{"current": s.Name})
	}
	t.emit(EventScanDone, summary)
	return summary
}

// selectedCandidates resolves the checked item IDs against the last scan plan.
func (t *TaskService) selectedCandidates(ids []string) []scan.Candidate {
	t.mu.Lock()
	plan := t.lastPlan
	t.mu.Unlock()
	if plan == nil {
		return nil
	}
	want := make(map[string]bool, len(ids))
	for _, id := range ids {
		want[id] = true
	}
	var out []scan.Candidate
	for _, c := range plan.Candidates {
		if want[c.RuleID] {
			out = append(out, c)
		}
	}
	return out
}

// Clean runs the core executor over the checked candidates, streaming per-item
// results. Every moved path lands in the OS trash, so it is reversible.
func (t *TaskService) Clean(ids []string) CleanResultDTO {
	cands := t.selectedCandidates(ids)
	taskID := newTaskID()

	result := CleanResultDTO{TaskID: taskID}
	if len(cands) == 0 {
		t.emit(EventCleanDone, result)
		return result
	}

	results := t.executor.Execute(t.ctx, cands, false)
	var allFreed int64
	var movedCount int
	for _, r := range results {
		if r.Err != nil {
			result.FailedCount++
			result.Results = append(result.Results, CleanItemDTO{
				RuleID: r.RuleID, Status: "failed", Note: r.Err.Error(),
			})
			t.emit(EventCleanItem, result.Results[len(result.Results)-1])
			continue
		}
		for _, s := range r.Skipped {
			result.SkippedCount++
			result.Results = append(result.Results, CleanItemDTO{
				RuleID: r.RuleID, Status: "skipped", Note: s.Reason,
			})
		}
		allFreed += r.FreedBytes
		movedCount += len(r.Moved)
		result.DeletedCount += len(r.Moved)
		result.Results = append(result.Results, CleanItemDTO{
			RuleID: r.RuleID, Status: "deleted",
		})
	}
	result.Reclaimed = allFreed

	// Remember this run's results so Undo can reverse exactly this clean.
	t.mu.Lock()
	t.taskRuns[taskID] = results
	t.history = append([]HistoryDTO{{
		ID:             taskID,
		StartedAt:      timeNow().Format("2006-01-02 15:04:05"),
		ReclaimedBytes: allFreed,
		DeletedCount:   movedCount,
		SkippedCount:   result.SkippedCount,
		FailedCount:    result.FailedCount,
		Method:         "trash",
		Results:        result.Results,
		Undoable:       movedCount > 0,
	}}, t.history...)
	t.mu.Unlock()

	t.emit(EventCleanDone, result)
	return result
}

// Undo reverses one clean run identified by its task id, restoring every moved
// path from the OS trash back to its original location.
func (t *TaskService) Undo(taskID string) bool {
	t.mu.Lock()
	results := t.taskRuns[taskID]
	t.mu.Unlock()
	if results == nil {
		return false
	}
	rep := t.executor.Undo(results)
	ok := len(rep.Failed) == 0

	t.mu.Lock()
	for i := range t.history {
		if t.history[i].ID == taskID {
			t.history[i].Undoable = false
			t.history[i].DeletedCount = 0
			t.history[i].ReclaimedBytes = 0
		}
	}
	delete(t.taskRuns, taskID)
	t.mu.Unlock()

	return ok && len(rep.Restored) > 0
}

// GetHistory returns recent clean runs for the History view (most recent first).
func (t *TaskService) GetHistory() []HistoryDTO {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]HistoryDTO, len(t.history))
	copy(out, t.history)
	return out
}

// regenRankVal ranks a regenerability for "worst" comparisons: higher = riskier.
func regenRankVal(r Regenerability) int {
	switch r {
	case Regenerable:
		return 0
	case Redownload:
		return 1
	default:
		return 2
	}
}

// Agents returns a per-agent breakdown for the Agents view. It aggregates the
// last scan plan's candidates by rule, splitting each agent's bytes across the
// session / cache / model data classes. If no scan has run yet it returns an
// empty slice — the caller should trigger Scan first.
func (t *TaskService) Agents() []AgentStatsDTO {
	t.mu.Lock()
	plan := t.lastPlan
	t.mu.Unlock()
	if plan == nil {
		return []AgentStatsDTO{}
	}

	byAgent := map[string]*AgentStatsDTO{}
	var order []string
	for _, c := range plan.Candidates {
		a, ok := byAgent[c.RuleID]
		if !ok {
			a = &AgentStatsDTO{
				ID:       c.RuleID,
				Name:     c.Name,
				Icon:     iconFor(string(c.Kind)),
				WorstReg: string(regenerabilityFor(c.Risk)),
			}
			byAgent[c.RuleID] = a
			order = append(order, c.RuleID)
		}
		// Split the measured bytes into the data class the frontend charts.
		switch c.Kind {
		case rule.KindSession:
			a.SessionBytes += c.SizeBytes
		case rule.KindModel:
			a.ModelBytes += c.SizeBytes
		default:
			a.CacheBytes += c.SizeBytes
		}
		a.TotalBytes += c.SizeBytes

		// Keep the highest-risk regenerability across the agent's items.
		regen := regenerabilityFor(c.Risk)
		if regenRankVal(regen) > regenRankVal(Regenerability(a.WorstReg)) {
			a.WorstReg = string(regen)
		}
	}

	out := make([]AgentStatsDTO, 0, len(order))
	for _, id := range order {
		out = append(out, *byAgent[id])
	}
	return out
}
