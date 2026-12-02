package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/HanoCode/CachePal/internal/core/clean"
	"github.com/HanoCode/CachePal/internal/core/rulestats"
	"github.com/HanoCode/CachePal/internal/core/scan"
	"github.com/HanoCode/CachePal/internal/core/trash"
)

// runMain 在受控 stdin/stdout 下运行 Main，返回退出码与 stdout 内容。
func runMain(t *testing.T, args ...string) (int, string) {
	t.Helper()
	var buf bytes.Buffer
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	code := Main(args)
	w.Close()
	os.Stdout = old
	if _, err := buf.ReadFrom(r); err != nil {
		t.Fatal(err)
	}
	return code, buf.String()
}

// fakeHomeWithCache 构造一个假 home，其中 ~/Library/Caches 下有一个超过阈值的缓存目录。
// generic.toml 中 Caches 根的 min_mb=150，小于阈值的条目会被跳过，因此这里用稀疏文件
// 把 blob 扩到 151MB（几乎不占磁盘）；同时让 CLI 测试不扫描真实用户目录（真实扫描需 10s+）。
func fakeHomeWithCache(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	cacheDir := filepath.Join(home, "Library", "Caches", "CliTestApp")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	blob := filepath.Join(cacheDir, "blob.bin")
	if err := os.WriteFile(blob, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(blob, 151<<20); err != nil {
		t.Fatal(err)
	}
	return home
}

// TestScanOutputsJSONOnly 验证 stdout 只有 JSON（AI-first 约定），
// 且候选项的勾选状态与可选性一致。用 --home 指向假目录避免扫真实数据。
func TestScanOutputsJSONOnly(t *testing.T) {
	home := fakeHomeWithCache(t)
	code, out := runMain(t, "scan", "--home", home)
	if code != 0 {
		t.Fatalf("scan exit = %d, stdout: %s", code, out)
	}
	var doc scanOutput
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("stdout 不是合法 JSON: %v\n%s", err, out)
	}
	// 假 home 里的缓存应被发现。
	found := false
	for _, c := range doc.Candidates {
		if c.RuleID == "generic:Caches" {
			found = true
		}
		if !c.Selectable() && c.Selected {
			t.Errorf("候选 %s（risk=%s）不可选却被标记选中", c.RuleID, c.Risk)
		}
	}
	if !found {
		t.Errorf("generic:Caches 未出现在假 home 的扫描结果中: %s", out)
	}
}

// TestCleanRequiresIDs 验证缺 --ids 时报错且退出码非零。
func TestCleanRequiresIDs(t *testing.T) {
	code, out := runMain(t, "clean")
	if code == 0 {
		t.Errorf("clean 缺 --ids 应失败，stdout: %s", out)
	}
}

// TestCleanUnknownIDFailsClosed 验证未知 id 不执行任何删除并返回非零码。
// --home 指向假目录，避免扫描真实用户目录。
func TestCleanUnknownIDFailsClosed(t *testing.T) {
	home := fakeHomeWithCache(t)
	code, out := runMain(t, "clean", "--ids", "no-such-rule", "--home", home)
	if code == 0 {
		t.Errorf("未知 id 应失败，stdout: %s", out)
	}
}

// TestVersionAndSchema 验证 version 与 schema 输出。
func TestVersionAndSchema(t *testing.T) {
	code, out := runMain(t, "version")
	if code != 0 || !strings.Contains(out, "CachePal") {
		t.Errorf("version 输出异常: code=%d out=%s", code, out)
	}
	code, out = runMain(t, "schema")
	if code != 0 {
		t.Fatalf("schema exit = %d", code)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("schema 不是合法 JSON: %v", err)
	}
}

// TestUnknownCommand 验证未知命令返回 3。
func TestUnknownCommand(t *testing.T) {
	code, _ := runMain(t, "bogus")
	if code != 3 {
		t.Errorf("unknown command exit = %d, want 3", code)
	}
}

// fakeHomeForJournal 构造带台账目录的假 home（UserConfigDir 跟随 HOME）。
func fakeHomeForJournal(t *testing.T) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	home, _ := os.UserHomeDir()
	return home
}

// TestPlanOutputsJSON 验证 plan 输出合法 JSON 且永不删除：
// dry-run 语义下候选只带 selected/selectable 元数据。
func TestPlanOutputsJSON(t *testing.T) {
	home := fakeHomeWithCache(t)
	code, out := runMain(t, "plan", "--home", home)
	if code != 0 {
		t.Fatalf("plan exit = %d, stdout: %s", code, out)
	}
	var doc planOutput
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("plan stdout 不是合法 JSON: %v\n%s", err, out)
	}
	if len(doc.Plan) == 0 {
		t.Fatalf("plan 无候选: %s", out)
	}
	for _, p := range doc.Plan {
		if p.RuleID == "" || p.Risk == "" {
			t.Errorf("plan 项缺 ruleId/risk: %+v", p)
		}
	}
	// generic:Caches 是 confirm 风险（默认不勾选），默认勾选合计应为 0，
	// 全量合计应为正——两个口径都必须如实下发。
	if doc.TotalBytes != 0 {
		t.Errorf("plan totalBytes（默认勾选）应为 0: %d", doc.TotalBytes)
	}
	if doc.TotalAllBytes <= 0 {
		t.Errorf("plan totalAllBytes 应为正: %d", doc.TotalAllBytes)
	}
}

// TestPlanDoesNotDelete 验证 plan 后假 home 的缓存文件仍然存在。
func TestPlanDoesNotDelete(t *testing.T) {
	home := fakeHomeWithCache(t)
	blob := filepath.Join(home, "Library", "Caches", "CliTestApp", "blob.bin")
	code, _ := runMain(t, "plan", "--home", home)
	if code != 0 {
		t.Fatalf("plan exit = %d", code)
	}
	if _, err := os.Lstat(blob); err != nil {
		t.Fatalf("plan 删除了缓存文件: %v", err)
	}
}

// TestHistoryOutputsJSON 验证 history 输出合法 JSON，且空数据时返回空数组。
func TestRulesStatsOutputsJSON(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := rulestats.Record(time.Now(), []string{"cli-rule"}, map[string]rulestats.Hit{
		"cli-rule": {Name: "CLI rule", Bytes: 64, Items: 1},
	}); err != nil {
		t.Fatal(err)
	}
	code, out := runMain(t, "rules", "stats", "--top", "1")
	if code != 0 {
		t.Fatalf("rules stats exit = %d, stdout: %s", code, out)
	}
	var doc struct {
		TotalScans int                  `json:"totalScans"`
		Rules      []rulestats.RuleStat `json:"rules"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("stdout 不是合法 JSON: %v\n%s", err, out)
	}
	if doc.TotalScans != 1 || len(doc.Rules) != 1 || doc.Rules[0].RuleID != "cli-rule" {
		t.Fatalf("rules stats doc=%+v", doc)
	}
}

func TestHistoryOutputsJSON(t *testing.T) {
	fakeHomeForJournal(t)
	code, out := runMain(t, "history")
	if code != 0 {
		t.Fatalf("history exit = %d, stdout: %s", code, out)
	}
	var doc historyOutput
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("history stdout 不是合法 JSON: %v\n%s", err, out)
	}
	if doc.Scans == nil || doc.Pending == nil {
		t.Errorf("history 空数据应为空数组而非 null: %+v", doc)
	}
}

// TestHistoryListsPendingJournal 验证台账中的未完成清理出现在 history.pending。
func TestHistoryListsPendingJournal(t *testing.T) {
	home := fakeHomeForJournal(t)
	seedCLIJournal(t, home, "hist-task1")
	code, out := runMain(t, "history")
	if code != 0 {
		t.Fatalf("history exit = %d", code)
	}
	var doc historyOutput
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("history stdout 不是合法 JSON: %v", err)
	}
	found := false
	for _, p := range doc.Pending {
		if p.TaskID == "hist-task1" {
			found = true
			if p.MovedCount != 1 {
				t.Errorf("pending MovedCount = %d, want 1", p.MovedCount)
			}
		}
	}
	if !found {
		t.Errorf("history.pending 未包含 hist-task1: %s", out)
	}
}

// TestUndoDryRunDoesNotRestore 验证缺 --yes 时 undo 只预览不执行。
func TestUndoDryRunDoesNotRestore(t *testing.T) {
	home := fakeHomeForJournal(t)
	seedCLIJournal(t, home, "undo-dry")
	code, out := runMain(t, "undo", "undo-dry", "--home", home)
	if code != 0 {
		t.Fatalf("undo dry-run exit = %d, stdout: %s", code, out)
	}
	var doc undoOutput
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("undo stdout 不是合法 JSON: %v", err)
	}
	if doc.Success {
		t.Error("dry-run 不应标记 success")
	}
	if doc.Note == "" {
		t.Error("dry-run 应带说明文案")
	}
	// 台账保留（未加 --yes）。
	j, _ := clean.LoadJournal(cliJournalPath(home, "undo-dry"))
	if j == nil {
		t.Error("dry-run 后台账不应被清除")
	}
}

// TestUndoUnknownTaskFails 验证撤销不存在的任务返回非零码。
func TestUndoUnknownTaskFails(t *testing.T) {
	home := fakeHomeForJournal(t)
	code, _ := runMain(t, "undo", "no-such-task", "--home", home)
	if code == 0 {
		t.Error("撤销不存在的任务应失败")
	}
}

// TestUndoRequiresTaskID 验证缺 task-id 时报错。
func TestUndoRequiresTaskID(t *testing.T) {
	fakeHomeForJournal(t)
	code, _ := runMain(t, "undo")
	if code == 0 {
		t.Error("undo 缺 task-id 应失败")
	}
}

// cliJournalPath 与 CLI journalDir 的 home 覆盖逻辑保持一致（仅测试用）。
func cliJournalPath(home, taskID string) string {
	return filepath.Join(home, ".cachepal", "journals", taskID+".json")
}

// seedCLIJournal 在假 home 的台账目录写入一条未完成台账。
func seedCLIJournal(t *testing.T, home, taskID string) {
	t.Helper()
	j := clean.NewJournal(taskID, time.Now(), []scan.Candidate{
		{RuleID: "r1", Name: "规则一", Paths: []string{"/tmp/a"}},
	}, clean.MethodTrash)
	j.RecordResult("r1", "规则一", []trash.Entry{{OriginalPath: "/tmp/a", TrashedName: home + "/.Trash/a.trashed"}})
	if err := clean.SaveJournal(cliJournalPath(home, taskID), j); err != nil {
		t.Fatal(err)
	}
}
