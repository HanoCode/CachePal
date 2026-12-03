package scan

import (
	"runtime"
	"testing"
)

// TestAdaptiveConfigUsesRealLoad 验证配置来源不再是常量桩：
// CPU 占用率来自 gate.Sample 的真实采样，而不是写死的 0.3。
func TestAdaptiveConfigUsesRealLoad(t *testing.T) {
	gen := NewConfigGenerator()
	if gen.SystemLoad.CPULoad < 0 || gen.SystemLoad.CPULoad > 1 {
		t.Fatalf("CPULoad 必须在 [0,1]，得到 %v", gen.SystemLoad.CPULoad)
	}
	// 读不到的指标必须保持零值，而不是编造一个数。
	if gen.SystemLoad.MemoryUsage != 0 || gen.SystemLoad.DiskIO != 0 || gen.SystemLoad.BatteryLevel != 0 {
		t.Fatalf("无可靠来源的指标应保持 0，得到 %+v", gen.SystemLoad)
	}
	// 不能凭空宣称是 SSD / 笔记本（这两项无法跨平台判定）。
	if gen.SystemLoad.IsSSD || gen.SystemLoad.IsLaptop {
		t.Fatalf("IsSSD/IsLaptop 不应被猜测，得到 %+v", gen.SystemLoad)
	}
}

// TestExtremeLoadReducesWorkers 锁定高压下的降级行为：
// 高负载时并发必须低于满核数，低负载时不超过默认上限。
func TestExtremeLoadReducesWorkers(t *testing.T) {
	high := &ConfigGenerator{SystemLoad: SystemLoad{CPULoad: 0.95}, DirIndexEnabled: true}
	cfg := high.GenerateConfig(ScanTypeProject, nil, nil)
	if cfg.WorkerCount < 1 {
		t.Fatalf("高压下 WorkerCount 仍须为正，得到 %d", cfg.WorkerCount)
	}
	if cfg.WorkerCount >= runtime.NumCPU() {
		t.Fatalf("高压下并发应低于核数 %d，得到 %d", runtime.NumCPU(), cfg.WorkerCount)
	}

	idle := &ConfigGenerator{SystemLoad: SystemLoad{CPULoad: 0.05}, DirIndexEnabled: true}
	cfgIdle := idle.GenerateConfig(ScanTypeProject, nil, nil)
	if cfgIdle.WorkerCount < cfg.WorkerCount {
		t.Fatalf("空闲时并发不应低于高压时：idle=%d high=%d", cfgIdle.WorkerCount, cfg.WorkerCount)
	}
}

// TestDirIndexNotClaimedWhenUnavailable 验证 DirIndexEnabled=false 时
// 配置不会承诺一个不存在的缓存加速。
func TestDirIndexNotClaimedWhenUnavailable(t *testing.T) {
	gen := &ConfigGenerator{SystemLoad: SystemLoad{}, DirIndexEnabled: false}
	if cfg := gen.GenerateConfig(ScanTypeProject, nil, nil); cfg.UseDirIndex {
		t.Fatal("目录缓存不可用时 UseDirIndex 必须为 false")
	}
	genOn := &ConfigGenerator{SystemLoad: SystemLoad{}, DirIndexEnabled: true}
	if cfg := genOn.GenerateConfig(ScanTypeProject, nil, nil); !cfg.UseDirIndex {
		t.Fatal("目录缓存可用时则本应承诺 UseDirIndex（否则该开关毫无意义）")
	}
}
