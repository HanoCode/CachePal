package scan

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/HanoCode/CachePal/internal/core/rule"
	"github.com/HanoCode/CachePal/internal/core/safety"
)

// TestScanHonoursCancellation 验证已取消的 ctx 会让扫描立即返回空计划，
// 且不会测量任何路径。worker 数量受 sem 上界控制（8），这里用大量规则
// 触发并行路径，确保取消在 worker 内部同样生效。
func TestScanHonoursCancellation(t *testing.T) {
	home := t.TempDir()
	// 建一个真实的缓存目录；若取消失效，它会被测量并出现在候选里。
	cacheDir := filepath.Join(home, "Library", "Caches", "SomeApp")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, "blob.bin"), make([]byte, 2048), 0o644); err != nil {
		t.Fatal(err)
	}

	// 20 条规则 > sem 上界 8，迫使部分 goroutine 排队。
	// ID 需唯一以满足校验器；取消语义与 ID 无关。
	many := make([]rule.Rule, 0, 20)
	for i := 0; i < 20; i++ {
		many = append(many, rule.Rule{
			ID: fmt.Sprintf("app-cache-%d", i), Name: "App cache", Risk: rule.RiskSafe,
			Mode: rule.PathModeContents, Kind: rule.KindDepCache,
			Paths: []string{"~/Library/Caches/SomeApp"},
		})
	}
	reg := &rule.Registry{Version: 1, Rules: many}
	if errs := reg.Validate(); len(errs) > 0 {
		t.Fatalf("invalid registry: %v", errs)
	}

	policy := safety.NewPolicy(home, reg.Protected, nil, nil, false)

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // 进入扫描前就已取消

	plan, err := New(reg, policy, home).Scan(ctx)
	if err != nil {
		t.Fatalf("Scan with cancelled ctx: %v", err)
	}
	if len(plan.Candidates) != 0 {
		t.Errorf("已取消的扫描仍返回 %d 个候选，want 0", len(plan.Candidates))
	}
}
