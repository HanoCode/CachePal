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

// TestScanCancelReturnsQuickly 验证「点取消后扫描立刻返回」这一交互承诺。
//
// 背景：规则 8 路并发测量，且 `Scan` 用 `wg.Wait()` 等**全部**规则测完才返回；
// 一旦某条慢规则（大缓存目录、外置盘、网络盘）不响应 ctx，取消后界面要等到
// 它测完才回到空闲，用户看到的就是「点了取消还要转好几秒」。
//
// 构造：一条规则指向 6 万个文件的大目录（遍历需要较长时间），在扫描进行到
// 中途时取消，要求 Scan 在取消后很短时间内返回、并且不产出任何候选。
func TestScanCancelReturnsQuickly(t *testing.T) {
	if testing.Short() {
		t.Skip("构建大目录较慢，-short 下跳过")
	}
	home := t.TempDir()
	big := filepath.Join(home, "Library", "Caches", "BigApp")
	for d := 0; d < 40; d++ {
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
	// 另一条不易被取消的规则：** 递归 glob，修复前它完全不看 ctx。
	deep := filepath.Join(home, "deep")
	for i := 0; i < 20; i++ {
		sub := filepath.Join(deep, fmt.Sprintf("d%02d", i))
		if err := os.MkdirAll(filepath.Join(sub, "nested"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(sub, "nested", "x.jsonl"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	reg := &rule.Registry{Version: 1, Rules: []rule.Rule{
		{
			ID: "big-cache", Name: "Big cache", Risk: rule.RiskSafe,
			Mode: rule.PathModeContents, Kind: rule.KindDepCache,
			Paths: []string{"~/Library/Caches/BigApp"},
		},
		{
			ID: "glob-cache", Name: "Glob cache", Risk: rule.RiskSafe,
			Mode: rule.PathModeGlob, Kind: rule.KindSession,
			Paths: []string{"~/deep/**/*.jsonl"},
		},
	}}
	if errs := reg.Validate(); len(errs) > 0 {
		t.Fatalf("invalid registry: %v", errs)
	}
	policy := safety.NewPolicy(home, reg.Protected, nil, nil, false)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		time.Sleep(80 * time.Millisecond)
		cancel()
	}()

	started := time.Now()
	plan, err := New(reg, policy, home).Scan(ctx)
	// 关键指标是「从取消到返回」的延迟，而不是整个扫描时长：构造大目录本身
	// 就要若干秒，修复前 Scan 会被 wg.Wait() 拖到所有规则测完（实测 10s+）。
	latency := time.Since(started) - 80*time.Millisecond
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if plan == nil || len(plan.Candidates) != 0 {
		t.Fatalf("取消后仍返回候选：%v", plan)
	}
	if latency > 2*time.Second {
		t.Fatalf("取消后 Scan 仍耗时 %v（want < 2s）", latency)
	}
}

// TestScanCancelFreesCallerImmediately 验证调用方在取消后不必等待测量协程
// 自行退出：即使某条规则的测量仍在收尾，Scan 也应已经返回。
func TestScanCancelFreesCallerImmediately(t *testing.T) {
	home := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // 一开始就已取消

	reg := &rule.Registry{Version: 1, Rules: []rule.Rule{{
		ID: "x", Name: "X", Risk: rule.RiskSafe,
		Mode: rule.PathModeContents, Kind: rule.KindDepCache,
		Paths: []string{"~/Library/Caches/X"},
	}}}
	policy := safety.NewPolicy(home, reg.Protected, nil, nil, false)

	started := time.Now()
	plan, err := New(reg, policy, home).Scan(ctx)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if len(plan.Candidates) != 0 {
		t.Fatal("已取消的扫描不应产出候选")
	}
	if elapsed := time.Since(started); elapsed > 500*time.Millisecond {
		t.Fatalf("已取消的扫描耗时 %v", elapsed)
	}
}
