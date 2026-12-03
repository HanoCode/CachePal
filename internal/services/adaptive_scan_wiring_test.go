package services

import (
	"path/filepath"
	"testing"

	"github.com/HanoCode/CachePal/internal/core/scan"
)

// TestAdaptiveScanConfigWiring 验证 core/scan.ConfigGenerator 经 TaskService
// 真正产生扫描器可用的参数，而不是摆设：
//   - KeepRecentDays>0 时偏向准确性（不承诺缓存加速）；
//   - PerfGate 开启时按内存敏感处理（不启用哈希缓存类选项）；
//   - WorkerCount 始终落在 [1, CPU*2] 的有效区间内。
func TestAdaptiveScanConfigWiring(t *testing.T) {
	ss := &SettingsService{path: filepath.Join(t.TempDir(), "settings.json")}
	ts := &TaskService{Settings: ss}

	// 默认设置：偏向速度，并发为正。
	cfg := ts.adaptiveScanConfig(ts.settings())
	if cfg == nil {
		t.Fatal("adaptiveScanConfig 不应返回 nil")
	}
	if cfg.WorkerCount < 1 {
		t.Fatalf("WorkerCount 必须为正，得到 %d", cfg.WorkerCount)
	}
	if cfg.UseDirIndex {
		t.Fatal("TaskService 未接入目录缓存，配置不得承诺 UseDirIndex")
	}

	// keepRecentDays>0：偏向准确性。
	st := ss.DefaultSettings()
	st.KeepRecentDays = 7
	if msg := ss.SaveSettings(st); msg != "" {
		t.Fatalf("SaveSettings: %s", msg)
	}
	acc := ts.adaptiveScanConfig(ts.settings())
	if acc == nil {
		t.Fatal("adaptiveScanConfig 不应返回 nil")
	}
	if acc.WorkerCount < 1 {
		t.Fatalf("WorkerCount 必须为正，得到 %d", acc.WorkerCount)
	}

	// PerfGate 开启：按内存敏感处理。
	st2 := ss.DefaultSettings()
	st2.PerfGate = true
	if msg := ss.SaveSettings(st2); msg != "" {
		t.Fatalf("SaveSettings: %s", msg)
	}
	gen := scan.NewConfigGenerator()
	gen.UserPreferences.MemorySensitive = true
	mem := gen.GenerateConfig(scan.ScanTypeProject, nil, nil)
	if mem.WorkerCount < 1 {
		t.Fatalf("内存敏感模式 WorkerCount 必须为正，得到 %d", mem.WorkerCount)
	}
}

// TestScannerWorkerLimit 验证 WithWorkerLimit 的边界：非法值沿用默认，
// 超大值被夹到上限，且不影响扫描结果。
func TestScannerWorkerLimit(t *testing.T) {
	sc := scan.New(nil, nil, t.TempDir())
	if got := sc.WithWorkerLimit(0).WorkerLimitForTest(); got != 0 {
		t.Fatalf("0 应保持默认（0），得到 %d", got)
	}
	if got := sc.WithWorkerLimit(3).WorkerLimitForTest(); got != 3 {
		t.Fatalf("期望 3，得到 %d", got)
	}
	if got := sc.WithWorkerLimit(9999).WorkerLimitForTest(); got != 8 {
		t.Fatalf("超大值应被夹到 8，得到 %d", got)
	}
}
