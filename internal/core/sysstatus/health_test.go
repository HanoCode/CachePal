package sysstatus

import "testing"

func TestHealthScoreFullMarks(t *testing.T) {
	s := Sample{
		CPU:    CPUStatus{Usage: 20},
		Memory: MemoryStatus{Total: 100, Used: 30, Pressure: 1},
		Disk:   DiskStat{Total: 100, Free: 60},
	}
	if got := healthScore(s, nil); got != 100 {
		t.Fatalf("健康机器应满分，得到 %d", got)
	}
}

func TestHealthScoreDeductions(t *testing.T) {
	s := Sample{
		CPU:     CPUStatus{Usage: 90},
		Memory:  MemoryStatus{Total: 100, Used: 95, Pressure: 4},
		Disk:    DiskStat{Total: 100, Free: 2},
		Battery: &BatteryStatus{MaxCapacity: 70, Cycles: 600},
	}
	// CPU -15, 内存 -20, 磁盘 -25, 电池 -10-5 = 25
	if got := healthScore(s, nil); got != 25 {
		t.Fatalf("期望 25，得到 %d", got)
	}
}

func TestHealthScoreUnknownMetricsDoNotPenalize(t *testing.T) {
	s := Sample{CPU: CPUStatus{Usage: -1}}
	if got := healthScore(s, nil); got != 100 {
		t.Fatalf("未知指标不应扣分，得到 %d", got)
	}
}

func TestHealthScoreSMART(t *testing.T) {
	ssd := &SSDInfo{Warning: 1, TempC: 70}
	if got := healthScore(Sample{}, ssd); got != 85 {
		t.Fatalf("SMART 告警应扣 15，得到 %d", got)
	}
}
