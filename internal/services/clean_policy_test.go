package services

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/HanoCode/CachePal/internal/core/clean"
	"github.com/HanoCode/CachePal/internal/core/identity"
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
	// 测试环境宿主 CPU/磁盘不可控；门禁行为由 gate 包单测覆盖，这里关闭。
	st.PerfGate = false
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
			Paths: []string{target}, SizeBytes: 100, Identity: []identity.FileIdentity{identity.Capture(target)}},
	}}

	res := ts.Clean([]string{"sensitive-rule"}, false)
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

// TestCleanPolicyRequiresExplicitSensitiveConfirm 验证 global confirmPolicy=never
// 不能替代 sensitive 的本次显式确认。
func TestCleanPolicyRequiresExplicitSensitiveConfirm(t *testing.T) {
	home := t.TempDir()
	target := filepath.Join(home, "session-dir")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "s.jsonl"), []byte("history"), 0o644); err != nil {
		t.Fatal(err)
	}

	ts, _ := wiredTask(t, home, func(st *Settings) {
		st.ConfirmPolicy = "never"
		st.RefCheckEnabled = false
	})
	ts.lastPlan = &scan.Plan{Candidates: []scan.Candidate{
		{RuleID: "sensitive-rule", Name: "Session", Risk: rule.RiskSensitive, Kind: rule.KindSession,
			Paths: []string{target}, SizeBytes: 100, Identity: []identity.FileIdentity{identity.Capture(target)}},
	}}

	res := ts.Clean([]string{"sensitive-rule"}, false)
	if !containsStatus(res, "skipped") {
		t.Fatalf("global never must not bypass sensitive confirmation: %+v", res.Results)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatal("sensitive directory was deleted without explicit confirmation")
	}

	res = ts.CleanWith([]string{"sensitive-rule"}, CleanOptions{ConfirmSensitive: true})
	if !containsStatus(res, "deleted") {
		t.Fatalf("explicit sensitive confirmation should allow cleanup: %+v", res.Results)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Error("confirmed sensitive directory was not removed")
	}
}

func containsStatus(res CleanResultDTO, status string) bool {
	for _, item := range res.Results {
		if item.Status == status {
			return true
		}
	}
	return false
}

// TestCleanPolicyBlocksMeasureOnly 验证 measure_only 未经二次确认不可清理。
func TestCleanPolicyBlocksMeasureOnly(t *testing.T) {
	home := t.TempDir()
	models := filepath.Join(home, ".ollama", "models")
	if err := os.MkdirAll(models, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(models, "w.bin"), []byte("w"), 0o644); err != nil {
		t.Fatal(err)
	}

	ts, _ := wiredTask(t, home, func(st *Settings) {
		st.ConfirmPolicy = "never"
		st.RefCheckEnabled = false // 本测试验证风险门控，不引入引用检查
	})
	ts.lastPlan = &scan.Plan{Candidates: []scan.Candidate{
		{RuleID: "ollama-models", Name: "Models", Risk: rule.RiskMeasureOnly, Kind: rule.KindModel,
			Paths: []string{models}, SizeBytes: 1, Identity: []identity.FileIdentity{identity.Capture(models)}},
	}}

	res := ts.Clean([]string{"ollama-models"}, false)
	if len(res.Results) != 1 || res.Results[0].Status != "skipped" {
		t.Fatalf("未二次确认的 measure_only 应被跳过: %+v", res.Results)
	}
	if _, err := os.Stat(models); err != nil {
		t.Fatalf("measure_only 路径不应被删除: %v, results=%+v", err, res.Results)
	}

	// 二次确认后走正常回收站流水线。
	res = ts.Clean([]string{"ollama-models"}, true)
	if len(res.Results) != 1 || res.Results[0].Status != "deleted" {
		t.Fatalf("已二次确认的 measure_only 应被清理: %+v", res.Results)
	}
	if _, err := os.Stat(models); !os.IsNotExist(err) {
		t.Fatalf("measure_only 路径应已被移入回收站: %v, results=%+v", err, res.Results)
	}
}
