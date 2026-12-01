package scan

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/HanoCode/CachePal/internal/core/rule"
	"github.com/HanoCode/CachePal/internal/core/safety"
)

// scanOne 用一条自定义 safe 规则扫描临时 home，避免依赖内置规则的路径变化。
func scanOne(t *testing.T, home, rel string, mod time.Time) Candidate {
	t.Helper()
	dir := filepath.Join(home, "Library", "Caches", rel)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(dir, "blob")
	if err := os.WriteFile(f, make([]byte, 4096), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(f, mod, mod); err != nil {
		t.Fatal(err)
	}

	reg := &rule.Registry{Rules: []rule.Rule{{
		ID:    "test-safe",
		Name:  "Test safe",
		Risk:  rule.RiskSafe,
		Mode:  rule.PathModeContents,
		Paths: []string{"~/Library/Caches/" + rel},
	}}}
	plan, err := New(reg, safety.NewPolicy(home, nil, nil, nil, false), home).Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range plan.Candidates {
		if c.RuleID == "test-safe" {
			return c
		}
	}
	t.Fatal("test-safe 未出现在扫描结果中")
	return Candidate{}
}

// TestRecentSafeItemNotPreSelected 验证 24h 内修改的 safe 项仍可选，但默认不勾选。
func TestRecentSafeItemNotPreSelected(t *testing.T) {
	home := t.TempDir()
	c := scanOne(t, home, "Recent", time.Now())
	if !c.NeedsReview {
		t.Fatal("最近修改的项应标记 NeedsReview")
	}
	if c.Selected {
		t.Fatal("最近修改的 safe 项不应被默认勾选")
	}
	if !c.Selectable() {
		t.Fatal("recency 只降低默认勾选，不得变成不可选")
	}
}

// TestOldSafeItemStillPreSelected 验证超过 24h 的 safe 项仍按风险语义预选。
func TestOldSafeItemStillPreSelected(t *testing.T) {
	home := t.TempDir()
	c := scanOne(t, home, "Old", time.Now().Add(-72*time.Hour))
	if c.NeedsReview {
		t.Fatal("72h 前的修改不应标记 NeedsReview")
	}
	if !c.Selected {
		t.Fatal("未近期修改的 safe 项应被默认勾选")
	}
}
