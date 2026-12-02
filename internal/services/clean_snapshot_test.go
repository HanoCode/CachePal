package services

import (
	"context"
	"os"
	"testing"

	"github.com/HanoCode/CachePal/internal/core/clean"
	"github.com/HanoCode/CachePal/internal/core/scan"
	"github.com/HanoCode/CachePal/internal/core/trash"
)

// failingUndoSpy simulates a transient restore failure (e.g. target in use).
// The ledger must survive so the user can retry after the conflict clears.
type failingUndoSpy struct {
	called bool
}

func (s *failingUndoSpy) Execute(_ context.Context, _ []scan.Candidate, _ bool, _ clean.Method) []clean.Result {
	return nil
}

func (s *failingUndoSpy) Undo(_ []clean.Result) *clean.UndoReport {
	s.called = true
	return &clean.UndoReport{Failed: []clean.Skip{{Path: "/tmp/a", Reason: "busy"}}}
}

func TestCleanSnapshotRoundTrip(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	results := []clean.Result{
		{RuleID: "r1", Moved: []trash.Entry{{OriginalPath: "/tmp/a", TrashedName: "/tmp/a.trash", Size: 128, MovedAt: "2026-12-02T00:00:00Z"}}},
		{RuleID: "r2"}, // permanent / failed results must not enter the undo ledger
	}
	if err := saveCleanSnapshot("task1", results); err != nil {
		t.Fatal(err)
	}
	got, err := loadCleanSnapshot("task1")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].RuleID != "r1" {
		t.Fatalf("snapshot=%+v", got)
	}
	entries := cleanSnapshotEntries(got)
	if len(entries) != 1 || entries[0].OriginalPath != "/tmp/a" || entries[0].SizeBytes != 128 {
		t.Fatalf("entries=%+v", entries)
	}
	if _, err := os.Stat(cleanSnapshotPath("task1")); err != nil {
		t.Fatalf("snapshot file missing: %v", err)
	}
}

func TestUndoUsesPersistedSnapshotAfterRestart(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	taskID := "restart-task"
	if err := saveCleanSnapshot(taskID, []clean.Result{{
		RuleID: "r1",
		Moved:  []trash.Entry{{OriginalPath: "/tmp/a", TrashedName: "/tmp/a.trash", Size: 128}},
	}}); err != nil {
		t.Fatal(err)
	}
	spy := &undoSpy{} // no in-memory taskRuns: this simulates a fresh process
	svc := &TaskService{
		executor: spy,
		taskRuns: map[string][]clean.Result{},
		history: []HistoryDTO{{
			ID: taskID, StartedAt: timeNow().Format("2006-01-02 15:04:05"),
			ReclaimedBytes: 128, DeletedCount: 1, Undoable: true, Source: "clean",
		}},
	}

	if !svc.Undo(taskID) {
		t.Fatal("undo from persisted snapshot should succeed")
	}
	if !spy.called || len(spy.entries) != 1 || spy.entries[0].OriginalPath != "/tmp/a" {
		t.Fatalf("undo ledger not passed to executor: spy=%+v", spy)
	}
	if svc.history[0].Undoable || svc.history[0].ReclaimedBytes != 0 {
		t.Fatalf("history not updated after undo: %+v", svc.history[0])
	}
	if _, err := os.Stat(cleanSnapshotPath(taskID)); !os.IsNotExist(err) {
		t.Fatalf("snapshot should be discarded after successful undo, got %v", err)
	}
}

func TestUndoFailureKeepsSnapshotForRetry(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	taskID := "retry-task"
	if err := saveCleanSnapshot(taskID, []clean.Result{{
		RuleID: "r1",
		Moved:  []trash.Entry{{OriginalPath: "/tmp/a", TrashedName: "/tmp/a.trash", Size: 128}},
	}}); err != nil {
		t.Fatal(err)
	}
	spy := &failingUndoSpy{}
	svc := &TaskService{
		executor: spy,
		taskRuns: map[string][]clean.Result{},
		history: []HistoryDTO{{
			ID: taskID, StartedAt: timeNow().Format("2006-01-02 15:04:05"),
			Undoable: true, Source: "clean",
		}},
	}

	if svc.Undo(taskID) {
		t.Fatal("failed restore must not report success")
	}
	if !spy.called {
		t.Fatal("executor was not called")
	}
	if _, err := os.Stat(cleanSnapshotPath(taskID)); err != nil {
		t.Fatalf("snapshot must remain for retry: %v", err)
	}
	if got := svc.GetHistory(); len(got) != 1 || !got[0].Undoable {
		t.Fatalf("history should still offer undo: %+v", got)
	}
}

func TestGetHistoryAttachesSnapshotAndReconcile(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	taskID := "history-task"
	if err := saveCleanSnapshot(taskID, []clean.Result{{
		RuleID: "r1",
		Moved:  []trash.Entry{{OriginalPath: "/tmp/a", TrashedName: "/tmp/a.trash", Size: 128}},
	}}); err != nil {
		t.Fatal(err)
	}
	svc := &TaskService{
		taskRuns: map[string][]clean.Result{},
		history: []HistoryDTO{{
			ID: taskID, StartedAt: timeNow().Format("2006-01-02 15:04:05"),
			ReclaimedBytes: 128, Undoable: true, Source: "clean",
			SpaceReconcile: &SpaceReconcileDTO{EstimatedBytes: 128, ActualBytes: 96},
		}},
	}

	got := svc.GetHistory()
	if len(got) != 1 {
		t.Fatalf("history=%+v", got)
	}
	if got[0].SnapshotCount != 1 || len(got[0].Snapshot) != 1 {
		t.Fatalf("snapshot not attached: %+v", got[0])
	}
	if got[0].SpaceReconcile == nil || got[0].SpaceReconcile.ActualBytes != 96 {
		t.Fatalf("reconcile not attached: %+v", got[0].SpaceReconcile)
	}
}

func TestCleanHistoryPersistsSpaceReconcile(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	saveCleanHistory([]HistoryDTO{{
		ID: "saved-task", StartedAt: timeNow().Format("2006-01-02 15:04:05"),
		SpaceReconcile: &SpaceReconcileDTO{
			EstimatedBytes: 2048,
			ActualBytes:    1024,
			Note:           "shared blocks",
		},
	}})
	got := loadCleanHistory()
	if len(got) != 1 || got[0].SpaceReconcile == nil {
		t.Fatalf("loaded history=%+v", got)
	}
	if got[0].SpaceReconcile.EstimatedBytes != 2048 || got[0].SpaceReconcile.ActualBytes != 1024 {
		t.Fatalf("reconcile lost: %+v", got[0].SpaceReconcile)
	}
}
