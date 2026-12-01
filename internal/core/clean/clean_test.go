package clean

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/HanoCode/CachePal/internal/core/identity"
	"github.com/HanoCode/CachePal/internal/core/rule"
	"github.com/HanoCode/CachePal/internal/core/safety"
	"github.com/HanoCode/CachePal/internal/core/scan"
	"github.com/HanoCode/CachePal/internal/core/trash"
)

// fakeTrash is a test backend that records moves and can be told to be
// unavailable, letting tests exercise the "refuse rather than hard-delete"
// path without touching a real trash.
type fakeTrash struct {
	available bool
	moved     []string
}

func (f *fakeTrash) Move(ctx context.Context, paths []string) ([]trash.Entry, error) {
	var out []trash.Entry
	for _, p := range paths {
		fi, _ := os.Stat(p)
		var sz int64
		if fi != nil {
			sz = fi.Size()
		}
		// Simulate the real move: the item leaves its original location.
		if err := os.Remove(p); err != nil {
			return out, err
		}
		f.moved = append(f.moved, p)
		out = append(out, trash.Entry{OriginalPath: p, TrashedName: p + ".trashed", Size: sz})
	}
	return out, nil
}
func (f *fakeTrash) Name() string    { return "fake" }
func (f *fakeTrash) Available() bool { return f.available }

// newCandidate builds a candidate with a fresh identity snapshot so the TOCTOU
// check passes.
func newCandidate(t *testing.T, paths ...string) scan.Candidate {
	t.Helper()
	c := scan.Candidate{RuleID: "t", Paths: paths, Risk: rule.RiskSafe}
	for _, p := range paths {
		c.Identity = append(c.Identity, identity.Capture(p))
	}
	return c
}

// TestDryRunDoesNotDelete confirms the executor's dry-run reports intent
// without touching the filesystem.
func TestDryRunDoesNotDelete(t *testing.T) {
	home := t.TempDir()
	target := filepath.Join(home, "cache")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(target, "x.bin")
	if err := os.WriteFile(f, make([]byte, 1024), 0o644); err != nil {
		t.Fatal(err)
	}

	policy := safety.NewPolicy(home, nil, nil, nil, false)
	cand := scan.Candidate{
		RuleID: "t", Paths: []string{target}, SizeBytes: 1024, Risk: rule.RiskSafe,
	}
	results := NewLocal(policy, &fakeTrash{available: true}).Execute(context.Background(), []scan.Candidate{cand}, true, MethodTrash)
	if len(results) != 1 {
		t.Fatalf("results = %d, want 1", len(results))
	}
	r := results[0]
	if !r.DryRun {
		t.Error("expected dry-run result")
	}
	if r.Err != nil {
		t.Fatalf("dry-run returned error: %v", r.Err)
	}
	if _, err := os.Stat(f); err != nil {
		t.Fatalf("dry-run deleted the file: %v", err)
	}
}

// TestNoPathDeleteRefused 验证系统级禁删项即使带二次确认标志，执行器也不
// 按路径删除（WinSxS / 特权包存储只走 Guide）。
func TestNoPathDeleteRefused(t *testing.T) {
	home := t.TempDir()
	target := filepath.Join(home, "winsxs")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(target, "component.dll")
	if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	cand := newCandidate(t, target)
	cand.Risk = rule.RiskMeasureOnly
	cand.NoPathDelete = true
	cand.ConfirmedMeasureOnly = true

	ft := &fakeTrash{available: true}
	results := NewLocal(safety.NewPolicy(home, nil, nil, nil, false), ft).Execute(
		context.Background(), []scan.Candidate{cand}, false, MethodTrash)
	if len(results) != 1 || results[0].Err == nil {
		t.Fatalf("no_path_delete 应被拒绝: %+v", results)
	}
	if len(ft.moved) != 0 {
		t.Errorf("回收站收到禁删项: %v", ft.moved)
	}
	if _, err := os.Stat(f); err != nil {
		t.Fatalf("禁删项被移除: %v", err)
	}
}

// TestNonSelectableRiskRefused 验证执行器会拒绝不可选风险的候选项
// （protected / unknown），即使调用方直接传入。
// 这些候选项不得进入回收站。measure_only 已按用户选择放开，走同一套安全闸门。
func TestNonSelectableRiskRefused(t *testing.T) {
	home := t.TempDir()
	target := filepath.Join(home, "models")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(target, "weights.bin")
	if err := os.WriteFile(f, make([]byte, 1024), 0o644); err != nil {
		t.Fatal(err)
	}

	policy := safety.NewPolicy(home, nil, nil, nil, false)
	for _, r := range []rule.Risk{rule.RiskProtected, rule.RiskUnknown} {
		cand := newCandidate(t, target)
		cand.Risk = r
		ft := &fakeTrash{available: true}
		results := NewLocal(policy, ft).Execute(context.Background(), []scan.Candidate{cand}, false, MethodTrash)
		if len(results) != 1 {
			t.Fatalf("risk %q: results = %d, want 1", r, len(results))
		}
		if results[0].Err == nil {
			t.Errorf("risk %q: expected refusal, got success", r)
		}
		if len(ft.moved) != 0 {
			t.Errorf("risk %q: trash received %v, want nothing", r, ft.moved)
		}
	}
	if _, err := os.Stat(f); err != nil {
		t.Fatalf("non-selectable candidate was removed: %v", err)
	}
}

// TestProtectedPathRefused confirms the executor's safety gate blocks a
// candidate pointing at a protected directory, in dry-run and for real.
func TestProtectedPathRefused(t *testing.T) {
	home := t.TempDir()
	protected := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(protected, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(protected, "id_rsa"), []byte("k"), 0o600); err != nil {
		t.Fatal(err)
	}

	policy := safety.NewPolicy(home, []string{"~/.ssh"}, nil, nil, false)
	cand := scan.Candidate{
		RuleID: "evil", Paths: []string{protected}, SizeBytes: 1, Risk: rule.RiskSafe,
	}
	for _, dry := range []bool{true, false} {
		results := NewLocal(policy, &fakeTrash{available: true}).Execute(context.Background(), []scan.Candidate{cand}, dry, MethodTrash)
		if len(results) != 1 {
			t.Fatalf("dry=%v: results = %d, want 1", dry, len(results))
		}
		if results[0].Err == nil {
			t.Errorf("dry=%v: protected path not refused", dry)
		}
	}
	// The file must still exist.
	if _, err := os.Stat(filepath.Join(protected, "id_rsa")); err != nil {
		t.Fatalf("protected file was touched: %v", err)
	}
}

// TestTrashUnavailableRefusesToDelete confirms the "offer nothing rather than
// hard-delete" guarantee: when the trash backend is unavailable the executor
// refuses and the file survives.
func TestTrashUnavailableRefusesToDelete(t *testing.T) {
	home := t.TempDir()
	f := filepath.Join(home, "cache.bin")
	if err := os.WriteFile(f, make([]byte, 512), 0o644); err != nil {
		t.Fatal(err)
	}
	policy := safety.NewPolicy(home, nil, nil, nil, false)
	cand := newCandidate(t, f)

	results := NewLocal(policy, &fakeTrash{available: false}).Execute(context.Background(), []scan.Candidate{cand}, false, MethodTrash)
	if len(results) != 1 || results[0].Err == nil {
		t.Fatalf("want refusal error, got %+v", results)
	}
	if _, err := os.Stat(f); err != nil {
		t.Fatal("file was deleted despite unavailable trash")
	}
}

// TestTwoPhaseDeleteMovesUnchanged confirms a normal candidate whose identity
// matches is moved to trash and the file leaves its original location.
func TestTwoPhaseDeleteMovesUnchanged(t *testing.T) {
	home := t.TempDir()
	f := filepath.Join(home, "cache.bin")
	if err := os.WriteFile(f, make([]byte, 512), 0o644); err != nil {
		t.Fatal(err)
	}
	policy := safety.NewPolicy(home, nil, nil, nil, false)
	ft := &fakeTrash{available: true}
	cand := newCandidate(t, f)

	results := NewLocal(policy, ft).Execute(context.Background(), []scan.Candidate{cand}, false, MethodTrash)
	if len(results) != 1 {
		t.Fatalf("results = %d", len(results))
	}
	r := results[0]
	if r.Err != nil {
		t.Fatalf("execute error: %v", r.Err)
	}
	if len(r.Moved) != 1 {
		t.Fatalf("moved = %d, want 1", len(r.Moved))
	}
	if _, err := os.Stat(f); !os.IsNotExist(err) {
		t.Errorf("original file still present after move: %v", err)
	}
}

// TestIdentityDriftAbortsOnlyThatPath is the TOCTOU guarantee: when one of two
// paths was replaced between scan and clean, only that path is skipped; the
// unchanged path still moves.
func TestIdentityDriftAbortsOnlyThatPath(t *testing.T) {
	home := t.TempDir()
	good := filepath.Join(home, "good.bin")
	bad := filepath.Join(home, "bad.bin")
	if err := os.WriteFile(good, make([]byte, 256), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bad, make([]byte, 256), 0o644); err != nil {
		t.Fatal(err)
	}
	policy := safety.NewPolicy(home, nil, nil, nil, false)
	cand := newCandidate(t, good, bad)

	// Simulate drift: replace bad's identity with one from a different file.
	other := filepath.Join(home, "other.bin")
	if err := os.WriteFile(other, make([]byte, 999), 0o644); err != nil {
		t.Fatal(err)
	}
	cand.Identity[1] = identity.Capture(other)

	ft := &fakeTrash{available: true}
	results := NewLocal(policy, ft).Execute(context.Background(), []scan.Candidate{cand}, false, MethodTrash)
	if len(results) != 1 {
		t.Fatalf("results = %d", len(results))
	}
	r := results[0]

	// good.bin moved; bad.bin skipped for identity drift.
	movedGood := false
	for _, m := range r.Moved {
		if m.OriginalPath == good {
			movedGood = true
		}
		if m.OriginalPath == bad {
			t.Error("drifted path was moved despite identity mismatch")
		}
	}
	if !movedGood {
		t.Error("unchanged path was not moved")
	}
	foundSkip := false
	for _, s := range r.Skipped {
		if s.Path == bad {
			foundSkip = true
		}
	}
	if !foundSkip {
		t.Errorf("drifted path not recorded as skipped: %+v", r.Skipped)
	}
	if _, err := os.Stat(good); !os.IsNotExist(err) {
		t.Error("good.bin still present")
	}
	if _, err := os.Stat(bad); err != nil {
		t.Error("bad.bin was removed despite identity drift")
	}
}

// undoTrash is a fake backend whose trashed copies really exist on disk, so
// Undo can restore them (the simple fakeTrash just deletes).
type undoTrash struct{ available bool }

func (undoTrash) Move(ctx context.Context, paths []string) ([]trash.Entry, error) {
	var out []trash.Entry
	for _, p := range paths {
		trashed := p + ".trashed"
		if err := os.Rename(p, trashed); err != nil {
			return out, err
		}
		out = append(out, trash.Entry{OriginalPath: p, TrashedName: trashed})
	}
	return out, nil
}
func (undoTrash) Name() string    { return "undo" }
func (undoTrash) Available() bool { return true }

// TestUndoRestoresMovedFiles confirms Undo renames each trash copy back to its
// original path, recreating it exactly where it was.
func TestUndoRestoresMovedFiles(t *testing.T) {
	home := t.TempDir()
	f := filepath.Join(home, "cache.bin")
	if err := os.WriteFile(f, []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	policy := safety.NewPolicy(home, nil, nil, nil, false)
	cand := newCandidate(t, f)

	results := NewLocal(policy, undoTrash{}).Execute(context.Background(), []scan.Candidate{cand}, false, MethodTrash)
	if _, err := os.Stat(f); !os.IsNotExist(err) {
		t.Fatal("file was not moved in the first place")
	}

	// Undo must put it back.
	rep := NewLocal(policy, undoTrash{}).Undo(results)
	if len(rep.Restored) != 1 || rep.Restored[0] != f {
		t.Fatalf("restored = %+v, want [%s]", rep.Restored, f)
	}
	data, err := os.ReadFile(f)
	if err != nil {
		t.Fatalf("restored file unreadable: %v", err)
	}
	if string(data) != "data" {
		t.Errorf("restored content = %q, want %q", data, "data")
	}
	if _, err := os.Stat(f + ".trashed"); !os.IsNotExist(err) {
		t.Error("trash copy still present after undo")
	}
}

// TestUndoReportsMissingTrashCopy confirms an emptied trash copy is reported as
// Missing, not silently treated as restored.
func TestUndoReportsMissingTrashCopy(t *testing.T) {
	home := t.TempDir()
	f := filepath.Join(home, "gone.bin")
	results := []Result{{
		RuleID: "t",
		Moved:  []trash.Entry{{OriginalPath: f, TrashedName: f + ".trashed"}},
	}}
	// The trashed copy does not exist (bin was emptied).
	rep := NewLocal(safety.NewPolicy(home, nil, nil, nil, false), undoTrash{}).Undo(results)
	if len(rep.Missing) != 1 || rep.Missing[0] != f {
		t.Fatalf("missing = %+v, want [%s]", rep.Missing, f)
	}
	if len(rep.Restored) != 0 {
		t.Errorf("restored = %+v, want empty", rep.Restored)
	}
}
func TestNilTrashFailsClosed(t *testing.T) {
	home := t.TempDir()
	f := filepath.Join(home, "x.bin")
	if err := os.WriteFile(f, make([]byte, 64), 0o644); err != nil {
		t.Fatal(err)
	}
	policy := safety.NewPolicy(home, nil, nil, nil, false)
	cand := newCandidate(t, f)
	results := NewLocal(policy, nil).Execute(context.Background(), []scan.Candidate{cand}, false, MethodTrash)
	if len(results) != 1 || results[0].Err == nil {
		t.Fatalf("nil trash must fail closed, got %+v", results)
	}
	if _, err := os.Stat(f); err != nil {
		t.Fatal("file was deleted with nil trash backend")
	}
}
