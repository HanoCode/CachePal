package scan

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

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

// TestScanCancelsMidWalk 验证扫描进行中取消能在亚秒级返回（对齐 mangodisk
// 的 cancellation latency 基准思路）：大目录树遍历到一半时 cancel，Scan
// 必须迅速返回且不产出候选。若遍历不检查 ctx，30k 文件要走完才返回。
func TestScanCancelsMidWalk(t *testing.T) {
	home := t.TempDir()
	big := filepath.Join(home, "Library", "Caches", "BigApp")
	// 20 × 1500 = 30,000 个小文件：保证 100ms 后取消时遍历仍在进行。
	for d := 0; d < 20; d++ {
		sub := filepath.Join(big, fmt.Sprintf("shard-%02d", d))
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		for f := 0; f < 1500; f++ {
			if err := os.WriteFile(filepath.Join(sub, fmt.Sprintf("f-%04d.bin", f)), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}

	many := []rule.Rule{{
		ID: "mid-walk-cancel", Name: "Big cache", Risk: rule.RiskSafe,
		Mode: rule.PathModeContents, Kind: rule.KindDepCache,
		Paths: []string{"~/Library/Caches/BigApp"},
	}}
	reg := &rule.Registry{Version: 1, Rules: many}
	if errs := reg.Validate(); len(errs) > 0 {
		t.Fatalf("invalid registry: %v", errs)
	}
	policy := safety.NewPolicy(home, reg.Protected, nil, nil, false)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		time.Sleep(100 * time.Millisecond)
		cancel()
	}()

	started := time.Now()
	plan, err := New(reg, policy, home).Scan(ctx)
	latency := time.Since(started)
	if err != nil {
		t.Fatalf("Scan mid-cancel returned error: %v", err)
	}
	if len(plan.Candidates) != 0 {
		t.Errorf("中途取消的扫描仍返回 %d 个候选，want 0", len(plan.Candidates))
	}
	// 宽松上限防 CI 抖动；取消正常生效时应在几百毫秒内返回。
	if latency > 2*time.Second {
		t.Errorf("取消后 Scan 仍耗时 %v（want < 2s），遍历可能未响应 ctx 取消", latency)
	}
}
