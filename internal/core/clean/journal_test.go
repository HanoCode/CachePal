package clean

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/HanoCode/CachePal/internal/core/rule"
	"github.com/HanoCode/CachePal/internal/core/scan"
	"github.com/HanoCode/CachePal/internal/core/trash"
)

func testCands() []scan.Candidate {
	return []scan.Candidate{
		{RuleID: "r1", Name: "规则一", Paths: []string{"/tmp/a"}, Risk: rule.RiskSafe},
		{RuleID: "r2", Name: "规则二", Paths: []string{"/tmp/b"}, Risk: rule.RiskSafe},
	}
}

// TestJournalRoundTrip 验证台账写入后读回保持运行态、候选与已移动条目。
func TestJournalRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "j.json")
	j := NewJournal("task1", time.Unix(1700000000, 0), testCands(), MethodTrash)
	j.RecordResult("r1", "规则一", []trash.Entry{{OriginalPath: "/tmp/a", TrashedName: "/tmp/a.trashed", Size: 10}})
	if err := SaveJournal(path, j); err != nil {
		t.Fatal(err)
	}
	got, err := LoadJournal(path)
	if err != nil || got == nil {
		t.Fatalf("load: got=%v err=%v", got, err)
	}
	if got.TaskID != "task1" || got.Status != JournalRunning || len(got.Entries) != 2 {
		t.Fatalf("bad journal: %+v", got)
	}
	if got.Entries[0].Moved[0].TrashedName != "/tmp/a.trashed" || !got.Entries[0].Done {
		t.Fatalf("bad entry: %+v", got.Entries[0])
	}
	if got.UncertainEntries() != 1 {
		t.Fatalf("uncertain=%d want 1", got.UncertainEntries())
	}
	if len(got.MovedEntries()) != 1 {
		t.Fatalf("moved=%d want 1", len(got.MovedEntries()))
	}
}

// TestJournalCorruptAndMissing 验证损坏/缺失台账按「无可恢复任务」处理，
// 不返回错误、不阻断清理。
func TestJournalCorruptAndMissing(t *testing.T) {
	dir := t.TempDir()
	if j, err := LoadJournal(filepath.Join(dir, "missing.json")); err != nil || j != nil {
		t.Fatalf("missing: j=%v err=%v", j, err)
	}
	bad := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(bad, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if j, err := LoadJournal(bad); err != nil || j != nil {
		t.Fatalf("corrupt: j=%v err=%v", j, err)
	}
}

// TestJournalMarkCompleted 验证正常结束标记可被识别（恢复入口应跳过）。
func TestJournalMarkCompleted(t *testing.T) {
	j := NewJournal("t", time.Now(), testCands(), MethodTrash)
	j.MarkCompleted()
	if j.Status != JournalCompleted {
		t.Fatalf("status=%q", j.Status)
	}
}

func TestJournalRecordResultAtKeepsSameRuleChildrenSeparate(t *testing.T) {
	j := NewJournal("t", time.Now(), []scan.Candidate{
		{RuleID: "same", Name: "parent", Paths: []string{"/tmp/a"}},
		{RuleID: "same", Name: "parent", Paths: []string{"/tmp/b"}},
	}, MethodTrash)
	j.RecordResultAt(0, "same", "a", []trash.Entry{{OriginalPath: "/tmp/a", TrashedName: "/tmp/a.trashed"}})
	j.RecordResultAt(1, "same", "b", []trash.Entry{{OriginalPath: "/tmp/b", TrashedName: "/tmp/b.trashed"}})
	if len(j.Entries) != 2 || len(j.Entries[0].Moved) != 1 || len(j.Entries[1].Moved) != 1 {
		t.Fatalf("same-rule children were merged: %+v", j.Entries)
	}
	if j.Entries[0].Moved[0].OriginalPath != "/tmp/a" || j.Entries[1].Moved[0].OriginalPath != "/tmp/b" {
		t.Fatalf("child results crossed: %+v", j.Entries)
	}
}

// TestJournalDiscard 验证台账清除幂等。
func TestJournalDiscard(t *testing.T) {
	path := filepath.Join(t.TempDir(), "j.json")
	j := NewJournal("t", time.Now(), testCands(), MethodTrash)
	if err := SaveJournal(path, j); err != nil {
		t.Fatal(err)
	}
	if err := DiscardJournal(path); err != nil {
		t.Fatal(err)
	}
	if err := DiscardJournal(path); err != nil { // 二次删除视为成功
		t.Fatal(err)
	}
	if j, _ := LoadJournal(path); j != nil {
		t.Fatalf("journal still present: %+v", j)
	}
}
