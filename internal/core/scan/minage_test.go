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

// TestWithMinAgeSkipsRecentEntries 验证 keepRecentDays 接线：
// 最近修改过的顶层条目不再出现在候选中，旧条目正常出现。
func TestWithMinAgeSkipsRecentEntries(t *testing.T) {
	home := t.TempDir()
	recent := filepath.Join(home, "Library", "Caches", "RecentApp")
	old := filepath.Join(home, "Library", "Caches", "OldApp")
	for _, dir := range []string{recent, old} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "blob.bin"), make([]byte, 4096), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// 把 OldApp 的 mtime 拨到 10 天前（RecentApp 保持刚创建）。
	past := time.Now().Add(-10 * 24 * time.Hour)
	if err := os.Chtimes(old, past, past); err != nil {
		t.Fatal(err)
	}

	reg := &rule.Registry{Version: 1, Rules: []rule.Rule{
		{ID: "recent-cache", Name: "Recent", Risk: rule.RiskSafe, Mode: rule.PathModeContents,
			Kind: rule.KindDepCache, Paths: []string{"~/Library/Caches/RecentApp"}},
		{ID: "old-cache", Name: "Old", Risk: rule.RiskSafe, Mode: rule.PathModeContents,
			Kind: rule.KindDepCache, Paths: []string{"~/Library/Caches/OldApp"}},
	}}
	policy := safety.NewPolicy(home, reg.Protected, nil, nil, false)

	// 7 天窗口：RecentApp 被排除，OldApp 保留。
	plan, err := New(reg, policy, home).WithMinAge(7).Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, c := range plan.Candidates {
		ids[c.RuleID] = true
	}
	if ids["recent-cache"] {
		t.Error("最近修改的条目应被 keepRecentDays 排除")
	}
	if !ids["old-cache"] {
		t.Error("10 天前的条目应保留在候选中")
	}

	// 不过滤时两者都出现。
	plan, err = New(reg, policy, home).Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ids = map[string]bool{}
	for _, c := range plan.Candidates {
		ids[c.RuleID] = true
	}
	if !ids["recent-cache"] || !ids["old-cache"] {
		t.Errorf("未启用过滤时两者都应出现: %+v", ids)
	}
}
