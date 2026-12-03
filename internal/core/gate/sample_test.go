package gate

import "testing"

// TestSampleNeverLies 锁定采样契约：读不到的指标必须 marked as such，
// 绝不能把「未知」伪装成 0（0 会被上层当成「机器很空闲」而放大并发）。
func TestSampleNeverLies(t *testing.T) {
	s := Sample()
	if s.NumCPU <= 0 {
		t.Fatalf("NumCPU 必须为正，得到 %d", s.NumCPU)
	}
	if !s.LoadOK {
		t.Log("本平台读不到负载：CPUUtilization 必须返回 false")
		if _, ok := s.CPUUtilization(); ok {
			t.Fatal("LoadOK=false 时 CPUUtilization 仍报告了可用值")
		}
	} else {
		util, ok := s.CPUUtilization()
		if !ok {
			t.Fatal("LoadOK=true 时 CPUUtilization 应返回可用值")
		}
		if util < 0 || util > 1 {
			t.Fatalf("归一化占用率必须在 [0,1]，得到 %v", util)
		}
	}
	if s.FreeOK && s.FreeBytes <= 0 {
		t.Fatalf("FreeOK=true 时可用字节必须为正，得到 %d", s.FreeBytes)
	}
}

// TestCPUUtilizationNormalizes 验证负载按核心数归一化并被夹到 1。
func TestCPUUtilizationNormalizes(t *testing.T) {
	s := Snapshot{Load: 4, LoadOK: true, NumCPU: 8}
	if util, ok := s.CPUUtilization(); !ok || util != 0.5 {
		t.Fatalf("4/8 应得到 0.5，得到 %v ok=%v", util, ok)
	}
	// 负载超过核心数（排队严重）时夹到 1，而不是返回 >1 的值。
	busy := Snapshot{Load: 64, LoadOK: true, NumCPU: 8}
	if util, _ := busy.CPUUtilization(); util != 1 {
		t.Fatalf("超载应夹到 1，得到 %v", util)
	}
	// 无核心数信息时不得瞎算。
	if _, ok := (Snapshot{Load: 1, LoadOK: true}).CPUUtilization(); ok {
		t.Fatal("NumCPU<=0 时应返回 false")
	}
}
