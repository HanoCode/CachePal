package services

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/HanoCode/CachePal/internal/core/clean"
	"github.com/HanoCode/CachePal/internal/core/rule"
	"github.com/HanoCode/CachePal/internal/core/safety"
	"github.com/HanoCode/CachePal/internal/core/scan"
	"github.com/HanoCode/CachePal/internal/core/trash"
)

// fakeAllTrash 记录移动并支持 unavailable 场景。
type fakeAllTrash struct{ available bool }

func (f fakeAllTrash) Name() string    { return "all-fake" }
func (f fakeAllTrash) Available() bool { return f.available }
func (f fakeAllTrash) Move(ctx context.Context, paths []string) ([]trash.Entry, error) {
	out := make([]trash.Entry, 0, len(paths))
	for _, p := range paths {
		if err := os.RemoveAll(p); err != nil {
			return out, err
		}
		out = append(out, trash.Entry{OriginalPath: p, TrashedName: p + ".t"})
	}
	return out, nil
}

// wiredTask 构造接入设置的 TaskService（跳过 Wails ServiceStartup，直接装配 core）。
func wiredTask(t *testing.T, home string, mutate func(*Settings)) (*TaskService, *SettingsService) {
	t.Helper()
	ss := &SettingsService{path: filepath.Join(t.TempDir(), "s.json")}
	st := ss.DefaultSettings()
	if mutate != nil {
		mutate(&st)
	}
	if msg := ss.SaveSettings(st); msg != "" {
		t.Fatalf("SaveSettings: %s", msg)
	}
	ts := &TaskService{
		ctx:      context.Background(),
		Settings: ss,
		executor: clean.NewLocalWithVetoer(safety.NewPolicy(home, nil, nil, nil, false), fakeAllTrash{available: true}, nil),
		taskRuns: map[string][]clean.Result{},
	}
	return ts, ss
}

// TestCleanPolicySkipsSensitiveWithoutConfirm 验证 Clean 前的授权闸门：
// confirmPolicy 非 never 时，sensitive 候选被跳过而不是被执行。
func TestCleanPolicySkipsSensitiveWithoutConfirm(t *testing.T) {
	home := t.TempDir()
	target := filepath.Join(home, "session-dir")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "s.jsonl"), []byte("history"), 0o644); err != nil {
		t.Fatal(err)
	}

	ts, _ := wiredTask(t, home, nil) // confirmPolicy 默认 always → sensitive 不放行
	ts.lastPlan = &scan.Plan{Candidates: []scan.Candidate{
		{RuleID: "sensitive-rule", Name: "Session", Risk: rule.RiskSensitive, Kind: rule.KindSession,
			Paths: []string{target}, SizeBytes: 100},
	}}

	res := ts.Clean([]string{"sensitive-rule"})
	found := false
	for _, item := range res.Results {
		if item.RuleID == "sensitive-rule" && item.Status == "skipped" {
			found = true
		}
	}
	if !found {
		t.Fatalf("sensitive 项应被授权闸门跳过: %+v", res.Results)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatal("sensitive 目录被删除，授权闸门失效")
	}
}

// TestCleanPolicyNeverAllowsSensitive 验证 confirmPolicy=never 时 sensitive 放行执行。
func TestCleanPolicyNeverAllowsSensitive(t *testing.T) {
	home := t.TempDir()
	target := filepath.Join(home, "session-dir")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "s.jsonl"), []byte("history"), 0o644); err != nil {
		t.Fatal(err)
	}

	ts, _ := wiredTask(t, home, func(st *Settings) { st.ConfirmPolicy = "never" })
	ts.lastPlan = &scan.Plan{Candidates: []scan.Candidate{
		{RuleID: "sensitive-rule", Name: "Session", Risk: rule.RiskSensitive, Kind: rule.KindSession,
			Paths: []string{target}, SizeBytes: 100},
	}}

	res := ts.Clean([]string{"sensitive-rule"})
	deleted := false
	for _, item := range res.Results {
		if item.RuleID == "sensitive-rule" && item.Status == "deleted" {
			deleted = true
		}
	}
	if !deleted {
		t.Fatalf("confirmPolicy=never 应放行 sensitive: %+v", res.Results)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Error("sensitive 目录未被删除")
	}
}

// TestCleanPolicyBlocksNonSelectable 验证 protected/measure_only 候选即使在 ids 里也被跳过。
func TestCleanPolicyBlocksNonSelectable(t *testing.T) {
	home := t.TempDir()
	models := filepath.Join(home, ".ollama", "models")
	if err := os.MkdirAll(models, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(models, "w.bin"), []byte("w"), 0o644); err != nil {
		t.Fatal(err)
	}

	ts, _ := wiredTask(t, home, func(st *Settings) { st.ConfirmPolicy = "never" })
	ts.lastPlan = &scan.Plan{Candidates: []scan.Candidate{
		{RuleID: "ollama-models", Name: "Models", Risk: rule.RiskMeasureOnly, Kind: rule.KindModel,
			Paths: []string{models}, SizeBytes: 1},
	}}

	res := ts.Clean([]string{"ollama-models"})
	skipped := false
	for _, item := range res.Results {
		if item.Status == "skipped" {
			skipped = true
		}
	}
	if !skipped {
		t.Fatalf("measure_only 应被跳过: %+v", res.Results)
	}
	if _, err := os.Stat(models); err != nil {
		t.Fatal("measure_only 路径被删除，风险闸门失效")
	}
}
