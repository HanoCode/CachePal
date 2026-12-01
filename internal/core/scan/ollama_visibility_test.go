package scan

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/HanoCode/CachePal/internal/core/rule"
	"github.com/HanoCode/CachePal/internal/core/safety"
)

// TestOllamaMeasureOnlyVisible 复现一个疑似缺陷：agents.toml 把 ~/.ollama 整体列为
// protected，而 ollama-models 的路径是 ~/.ollama/models。measureRule 先调用
// policy.CheckAll，子路径落在 protected 目录下，会被整体拒绝，导致 measure_only 项
// 根本不出现在扫描结果里。
// 期望行为：measure_only 项应可见但不可选（仅测量 + 复制官方命令）。
func TestOllamaMeasureOnlyVisible(t *testing.T) {
	home := t.TempDir()
	models := filepath.Join(home, ".ollama", "models")
	if err := os.MkdirAll(models, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(models, "weights.bin"), make([]byte, 4096), 0o644); err != nil {
		t.Fatal(err)
	}

	reg, err := rule.LoadBuiltin()
	if err != nil {
		t.Fatalf("LoadBuiltin: %v", err)
	}
	policy := safety.NewPolicy(home, reg.Protected, nil, nil, false)
	plan, err := New(reg, policy, home).Scan(context.Background())
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}

	for _, c := range plan.Candidates {
		if c.RuleID != "ollama-models" {
			continue
		}
		if c.Risk != rule.RiskMeasureOnly {
			t.Errorf("ollama-models risk = %q, want measure_only", c.Risk)
		}
		if c.Selectable() {
			t.Error("ollama-models 应不可选：measure_only 只测量 + 复制官方命令")
		}
		if c.Selected {
			t.Error("ollama-models 默认不应勾选")
		}
		if len(c.Guide) != 2 || c.Guide[0] != "ollama" || c.Guide[1] != "rm" {
			t.Errorf("ollama-models Guide = %v, want [ollama rm]", c.Guide)
		}
		if c.SizeBytes < 4096 {
			t.Errorf("ollama-models size = %d, want >= 4096", c.SizeBytes)
		}
		return
	}
	t.Error("ollama-models 未出现在扫描结果中：疑似被 protected 的 ~/.ollama 整体拦截")
}
