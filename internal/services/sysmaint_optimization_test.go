package services

import (
	"testing"
)

// TestSystemOptimizationPresetFailClosed 验证方案接口的失败关闭语义：
// 扫描 ID 过期或方案未知时返回空列表，前端据此维持当前草稿。
func TestSystemOptimizationPresetFailClosed(t *testing.T) {
	svc := &SystemOptimizationService{}
	catalog := svc.Scan()
	if len(catalog.Items) == 0 {
		t.Skip("当前平台无系统优化项（非 darwin 构建跑此用例时直接跳过）")
	}

	if got := svc.Preset(catalog.ScanID, "smart"); len(got.IDs) == 0 {
		t.Fatal("有效扫描 + 合法方案应返回期望状态列表")
	}
	if got := svc.Preset("expired-scan", "smart"); len(got.IDs) != 0 {
		t.Errorf("过期 scanID 应返回空列表，got %v", got.IDs)
	}
	if got := svc.Preset(catalog.ScanID, "manual"); len(got.IDs) != 0 {
		t.Errorf("manual 不经后端下发，应返回空列表，got %v", got.IDs)
	}
	if got := svc.Preset(catalog.ScanID, "bogus"); len(got.IDs) != 0 {
		t.Errorf("未知方案应返回空列表，got %v", got.IDs)
	}
}

// TestSystemOptimizationPresetAdditive 验证方案期望状态包含全部已优化项（只增不减）。
func TestSystemOptimizationPresetAdditive(t *testing.T) {
	svc := &SystemOptimizationService{}
	catalog := svc.Scan()
	if len(catalog.Items) == 0 {
		t.Skip("当前平台无系统优化项（非 darwin 构建跑此用例时直接跳过）")
	}

	unchanged := svc.Preset(catalog.ScanID, "unchanged")
	smart := svc.Preset(catalog.ScanID, "smart")
	optimized := map[string]bool{}
	for _, item := range catalog.Items {
		if item.Optimized {
			optimized[item.ID] = true
		}
	}
	for _, id := range unchanged.IDs {
		if !optimized[id] {
			t.Errorf("unchanged 应与已优化项一致，多余项 %s", id)
		}
	}
	for _, id := range optimizedIds(optimized) {
		found := false
		for _, want := range smart.IDs {
			if want == id {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("smart 只增不减：已优化项 %s 不应被移出期望状态", id)
		}
	}
}

func optimizedIds(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for id := range m {
		out = append(out, id)
	}
	return out
}
