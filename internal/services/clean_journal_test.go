package services

import (
	"context"
	"testing"
	"time"

	"github.com/HanoCode/CachePal/internal/core/clean"
	"github.com/HanoCode/CachePal/internal/core/scan"
	"github.com/HanoCode/CachePal/internal/core/trash"
)

// undoSpy 只记录 Undo 是否收到恢复条目，不碰真实文件系统。
type undoSpy struct {
	called  bool
	entries []trash.Entry
}

func (s *undoSpy) Execute(_ context.Context, _ []scan.Candidate, _ bool, _ clean.Method) []clean.Result {
	return nil
}
func (s *undoSpy) Undo(results []clean.Result) *clean.UndoReport {
	s.called = true
	for _, r := range results {
		s.entries = append(s.entries, r.Moved...)
	}
	return &clean.UndoReport{Restored: []string{"/tmp/a"}}
}

func seedPending(t *testing.T, taskID string) {
	t.Helper()
	j := clean.NewJournal(taskID, time.Now(), []scan.Candidate{
		{RuleID: "r1", Name: "规则一", Paths: []string{"/tmp/a"}},
	}, clean.MethodTrash)
	j.RecordResult("r1", "规则一", []trash.Entry{{OriginalPath: "/tmp/a", TrashedName: "/tmp/a.trashed"}})
	if err := clean.SaveJournal(cleanJournalPath(taskID), j); err != nil {
		t.Fatal(err)
	}
}

// TestRecoverPendingRestoresAndClears 验证恢复入口复用 Undo 并清除台账。
func TestRecoverPendingRestoresAndClears(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	spy := &undoSpy{}
	svc := &TaskService{executor: spy, activeCleanTasks: map[string]bool{}}

	seedPending(t, "task1")
	pending := svc.PendingCleans()
	if len(pending) != 1 || pending[0].MovedCount != 1 {
		t.Fatalf("pending=%+v", pending)
	}
	rep := svc.RecoverPending()
	if rep.Restored != 1 || !spy.called || len(spy.entries) != 1 {
		t.Fatalf("rep=%+v spy=%+v", rep, spy)
	}
	if got := svc.PendingCleans(); len(got) != 0 {
		t.Fatalf("pending after recover=%+v", got)
	}
}

// TestPendingCleansSkipsActiveTask 验证同进程活跃清理不被当作可恢复任务。
func TestPendingCleansSkipsActiveTask(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	svc := &TaskService{executor: &undoSpy{}, activeCleanTasks: map[string]bool{}}
	seedPending(t, "running")
	svc.activeCleanTasks["running"] = true
	if got := svc.PendingCleans(); len(got) != 0 {
		t.Fatalf("active task must be skipped: %+v", got)
	}
}

// TestPendingCleansNoJournal 验证无台账目录时返回空（不报错）。
func TestPendingCleansNoJournal(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	svc := &TaskService{executor: &undoSpy{}, activeCleanTasks: map[string]bool{}}
	if got := svc.PendingCleans(); len(got) != 0 {
		t.Fatalf("got=%+v", got)
	}
}
