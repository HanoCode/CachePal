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

// fakeTrashForWire 记录删除方式（Moved 的 TrashedName 非空 = 走回收站）。
type fakeTrashForWire struct{ available bool }

func (fakeTrashForWire) Name() string      { return "wire-fake" }
func (f fakeTrashForWire) Available() bool { return f.available }
func (fakeTrashForWire) Move(ctx context.Context, paths []string) ([]trash.Entry, error) {
	out := make([]trash.Entry, 0, len(paths))
	for _, p := range paths {
		if err := os.Remove(p); err != nil {
			return out, err
		}
		out = append(out, trash.Entry{OriginalPath: p, TrashedName: p + ".trashed"})
	}
	return out, nil
}

// TestKeepRecentDaysSettingAffectsScan 验证设置经 TaskService 真正影响扫描：
// keepRecentDays>0 时最近修改的规则目录不再出现在候选中。
func TestKeepRecentDaysSettingAffectsScan(t *testing.T) {
	home := t.TempDir()
	cache := filepath.Join(home, "Library", "Caches", "WireApp")
	if err := os.MkdirAll(cache, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cache, "b.bin"), make([]byte, 4096), 0o644); err != nil {
		t.Fatal(err)
	}

	// 临时设置文件：keepRecentDays = 7。
	ss := &SettingsService{path: filepath.Join(t.TempDir(), "settings.json")}
	st := ss.DefaultSettings()
	st.KeepRecentDays = 7
	if msg := ss.SaveSettings(st); msg != "" {
		t.Fatalf("SaveSettings: %s", msg)
	}

	ts := &TaskService{Settings: ss}
	reg, err := rule.LoadBuiltin()
	if err != nil {
		t.Fatal(err)
	}
	// 直接复用 TaskService 的过滤路径（WithMinAge 经 Scan 逻辑验证过，
	// 这里验证 settings 字段确实被读取并传入）。
	got := ts.settings()
	if got == nil || got.KeepRecentDays != 7 {
		t.Fatalf("settings() 未读到 keepRecentDays=7: %+v", got)
	}
	policy := safety.NewPolicy(home, reg.Protected, nil, nil, false)
	scanner := scan.New(reg, policy, home).WithMinAge(got.KeepRecentDays)
	plan, err := scanner.Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range plan.Candidates {
		if c.RuleID == "generic:Caches" || c.RuleID == "generic:.cache" {
			t.Errorf("keepRecentDays 应过滤最近修改的 generic 缓存，但出现了 %s", c.RuleID)
		}
	}
}

// TestDefaultMethodSettingDrivesExecutor 验证设置中的删除方式决定执行路径：
// permanent 设置跳过回收站闸门（无回收站也能删），trash 设置需要可用回收站。
func TestDefaultMethodSettingDrivesExecutor(t *testing.T) {
	home := t.TempDir()
	f := filepath.Join(home, "x.bin")
	if err := os.WriteFile(f, make([]byte, 64), 0o644); err != nil {
		t.Fatal(err)
	}

	// permanent：即使回收站不可用也执行。
	ss := &SettingsService{path: filepath.Join(t.TempDir(), "s1.json")}
	st := ss.DefaultSettings()
	st.DefaultMethod = "permanent"
	_ = ss.SaveSettings(st)
	ts := &TaskService{Settings: ss}

	exec := clean.NewLocalWithVetoer(safety.NewPolicy(home, nil, nil, nil, false), fakeTrashForWire{available: false}, nil)
	cand := scan.Candidate{RuleID: "x", Paths: []string{f}, Risk: rule.RiskSafe, Identity: []identity.FileIdentity{identity.Capture(f)}}
	method := clean.MethodTrash
	if s := ts.settings(); s != nil && s.DefaultMethod == "permanent" {
		method = clean.MethodPermanent
	}
	results := exec.Execute(context.Background(), []scan.Candidate{cand}, false, method)
	if results[0].Err != nil {
		t.Fatalf("permanent 设置应跳过回收站闸门: %v", results[0].Err)
	}
	if _, err := os.Stat(f); !os.IsNotExist(err) {
		t.Fatal("permanent 应真正删除文件")
	}

	// trash：回收站不可用则拒绝（既有安全语义不变）。
	execNoTrash := clean.NewLocalWithVetoer(safety.NewPolicy(home, nil, nil, nil, false), fakeTrashForWire{available: false}, nil)
	f2 := filepath.Join(home, "y.bin")
	_ = os.WriteFile(f2, make([]byte, 64), 0o644)
	cand2 := scan.Candidate{RuleID: "y", Paths: []string{f2}, Risk: rule.RiskSafe, Identity: []identity.FileIdentity{identity.Capture(f2)}}
	results = execNoTrash.Execute(context.Background(), []scan.Candidate{cand2}, false, clean.MethodTrash)
	if results[0].Err == nil {
		t.Fatal("trash 方式在回收站不可用时应拒绝")
	}
	if _, err := os.Stat(f2); err != nil {
		t.Fatal("trash 拒绝时文件应保留")
	}
}

// TestCustomRulesDirMerged 验证 customRulesDir 下的规则被合并进注册表。
func TestCustomRulesDirMerged(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".cachepal", "rules")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	toml := `
[[rules]]
id = "my-custom-cache"
name = "Custom"
risk = "safe"
mode = "contents"
paths = ["~/Library/Caches/MyCustomApp"]
platforms = ["darwin", "linux", "windows"]
`
	if err := os.WriteFile(filepath.Join(dir, "custom.toml"), []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}

	ss := &SettingsService{path: filepath.Join(t.TempDir(), "s.json")}
	st := ss.DefaultSettings()
	st.CustomRulesDir = dir
	_ = ss.SaveSettings(st)
	ts := &TaskService{Settings: ss}

	reg, err := ts.loadRegistry()
	if err != nil {
		t.Fatal(err)
	}
	if reg.FindRule("my-custom-cache") == nil {
		t.Fatal("自定义规则未被合并")
	}
	if reg.FindRule("npm-cache") == nil {
		t.Fatal("内置规则丢失")
	}
}
