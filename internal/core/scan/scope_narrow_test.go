package scan

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/HanoCode/CachePal/internal/core/rule"
	"github.com/HanoCode/CachePal/internal/core/safety"
)

// TestScopeNarrowsWiderRulePathToIntersection 规则路径比范围更宽时只取交集（范围根本身），
// 范围之外的兄弟目录不计入，而不是整条规则被丢弃。
func TestScopeNarrowsWiderRulePathToIntersection(t *testing.T) {
	home := t.TempDir()
	scopeRoot := filepath.Join(home, "npm", "_cacache", "sub")
	writeScopeFixture(t, filepath.Join(scopeRoot, "blob.bin"), 4096)
	writeScopeFixture(t, filepath.Join(home, "npm", "_cacache", "other", "blob.bin"), 4096)

	reg := &rule.Registry{Version: 1, Rules: []rule.Rule{{
		ID: "npm", Name: "npm", Risk: rule.RiskSafe, Mode: rule.PathModeWhole,
		Kind: rule.KindDepCache, Regenerable: true, Impact: "test",
		Paths: []string{"~/npm/_cacache"},
	}}}
	policy := safety.NewPolicy(home, nil, nil, nil, false)

	plan, err := New(reg, policy, home).WithScope([]string{scopeRoot}).Scan(context.Background())
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if len(plan.Candidates) != 1 {
		t.Fatalf("候选数量 = %d，want 1", len(plan.Candidates))
	}
	c := plan.Candidates[0]
	if len(c.Paths) != 1 || c.Paths[0] != scopeRoot {
		t.Fatalf("路径 = %v，want [%s]", c.Paths, scopeRoot)
	}
	if c.SizeBytes < 4096 || c.SizeBytes >= 8192 {
		t.Errorf("size = %d，应只包含范围内的 4096 字节", c.SizeBytes)
	}
}
