package clean

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/HanoCode/CachePal/internal/core/scan"
	"github.com/HanoCode/CachePal/internal/core/trash"
)

func TestJournalAppendReplayAndTruncatedTail(t *testing.T) {
	path := filepath.Join(t.TempDir(), "task.json")
	j := NewJournal("task", time.Now(), []scan.Candidate{{RuleID: "r", Paths: []string{"a"}}, {RuleID: "r", Paths: []string{"b"}}}, MethodTrash)
	if err := SaveJournal(path, j); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(path)
	for i, p := range []string{"a", "b"} {
		if err := AppendJournalResult(path, i, "r", p, []trash.Entry{{OriginalPath: p, TrashedName: p + ".trash"}}); err != nil {
			t.Fatal(err)
		}
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Fatal("checkpoint 重写了初始清单")
	}
	f, err := os.OpenFile(path+".events", os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString(`{"index":1`)
	_ = f.Close()
	loaded, err := LoadJournal(path)
	if err != nil || loaded == nil || len(loaded.MovedEntries()) != 2 || loaded.UncertainEntries() != 0 {
		t.Fatalf("重放失败: %+v, %v", loaded, err)
	}
	if err := DiscardJournal(path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path + ".events"); !os.IsNotExist(err) {
		t.Fatal("追加日志未清除")
	}
}
