package scan

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/HanoCode/CachePal/internal/core/rule"
	"github.com/HanoCode/CachePal/internal/core/safety"
)

// writeScopeFixture 在 path 写入 n 字节文件，并自动创建父目录。
func writeScopeFixture(t *testing.T, path string, n int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, make([]byte, n), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestScopeLimitsFixedPathCandidates 固定路径规则：范围外的缓存不出现在候选中。
func TestScopeLimitsFixedPathCandidates(t *testing.T) {
	home := t.TempDir()
	writeScopeFixture(t, filepath.Join(home, "Library", "Caches", "AppA", "blob.bin"), 4096)
	writeScopeFixture(t, filepath.Join(home, "work", "cache", "blob.bin"), 4096)

	reg := &rule.Registry{Version: 1, Rules: []rule.Rule{
		{ID: "app-a", Name: "App A", Risk: rule.RiskSafe, Mode: rule.PathModeWhole,
			Kind: rule.KindDepCache, Regenerable: true, Impact: "test", Paths: []string{"~/Library/Caches/AppA"}},
		{ID: "work-cache", Name: "Work", Risk: rule.RiskSafe, Mode: rule.PathModeWhole,
			Kind: rule.KindDepCache, Regenerable: true, Impact: "test", Paths: []string{"~/work/cache"}},
	}}
	policy := safety.NewPolicy(home, nil, nil, nil, false)

	plan, err := New(reg, policy, home).WithScope([]string{filepath.Join(home, "work")}).Scan(context.Background())
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	got := map[string]bool{}
	for _, c := range plan.Candidates {
		got[c.RuleID] = true
	}
	if got["app-a"] {
		t.Error("范围外的 app-a 不应出现在候选中")
	}
	if !got["work-cache"] {
		t.Error("范围内的 work-cache 应出现在候选中")
	}
}

// TestScopeReplacesDiscoverRoots 发现式规则：设置范围后只在范围内查找项目。
func TestScopeReplacesDiscoverRoots(t *testing.T) {
	home := t.TempDir()
	writeScopeFixture(t, filepath.Join(home, "work", "proj", "package.json"), 2)
	writeScopeFixture(t, filepath.Join(home, "work", "proj", "node_modules", ".cache", "x.bin"), 4096)
	writeScopeFixture(t, filepath.Join(home, "other", "proj", "package.json"), 2)
	writeScopeFixture(t, filepath.Join(home, "other", "proj", "node_modules", ".cache", "x.bin"), 4096)

	reg := &rule.Registry{Version: 1, Rules: []rule.Rule{{
		ID: "proj-nm", Name: "nm", Risk: rule.RiskConfirm, Mode: rule.PathModeWhole,
		Kind: rule.KindDepCache, Regenerable: true, Impact: "test",
		DiscoverRoots: []string{"~"}, DiscoverMarker: "package.json",
		DiscoverSubdir: "node_modules/.cache", DiscoverDepth: 4,
	}}}
	policy := safety.NewPolicy(home, nil, nil, nil, false)

	plan, err := New(reg, policy, home).WithScope([]string{filepath.Join(home, "work")}).Scan(context.Background())
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if len(plan.Candidates) != 1 {
		t.Fatalf("候选数量 = %d，want 1", len(plan.Candidates))
	}
	paths := plan.Candidates[0].Paths
	want := filepath.Join(home, "work", "proj", "node_modules", ".cache")
	if len(paths) != 1 || paths[0] != want {
		t.Fatalf("路径 = %v，want [%s]", paths, want)
	}
}

// TestScopeEmptyMeansWholeDisk 未设置范围（全盘）时不做任何限制。
func TestScopeEmptyMeansWholeDisk(t *testing.T) {
	home := t.TempDir()
	writeScopeFixture(t, filepath.Join(home, "Library", "Caches", "AppA", "blob.bin"), 4096)
	reg := &rule.Registry{Version: 1, Rules: []rule.Rule{{
		ID: "app-a", Name: "App A", Risk: rule.RiskSafe, Mode: rule.PathModeWhole,
		Kind: rule.KindDepCache, Regenerable: true, Impact: "test", Paths: []string{"~/Library/Caches/AppA"},
	}}}
	policy := safety.NewPolicy(home, nil, nil, nil, false)

	plan, err := New(reg, policy, home).WithScope(nil).Scan(context.Background())
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if len(plan.Candidates) != 1 {
		t.Fatalf("全盘时应保留全部候选，got %d", len(plan.Candidates))
	}
}

// TestScopeBoundaryIsSegmentAware 边界按路径段比较，"bc" 不是 "b" 的子目录。
func TestScopeBoundaryIsSegmentAware(t *testing.T) {
	base := filepath.Join(t.TempDir(), "a", "b")
	if underScopeDir(filepath.Join(base+"c", "x"), base) {
		t.Error("兄弟目录 bc 不应被视为 b 之下")
	}
	if !underScopeDir(filepath.Join(base, "c"), base) {
		t.Error("b/c 应位于 b 之下")
	}
	if underScopeDir(base, base) {
		t.Error("根目录本身不算严格位于其下（相等由 inScope 处理）")
	}
}

// TestNormalizeScopeDropsInvalidAndDedups 规范化：丢弃空值与相对路径，展开 ~，去重。
func TestNormalizeScopeDropsInvalidAndDedups(t *testing.T) {
	home := t.TempDir()
	got := normalizeScope([]string{"", "   ", "rel/x", home + string(filepath.Separator), home, "~/w"}, home)
	if len(got) != 2 {
		t.Fatalf("规范化结果 = %v，want 2 项（home 与 home/w）", got)
	}
	if got[0] != filepath.Clean(home) {
		t.Errorf("第一项 = %q，want %q", got[0], filepath.Clean(home))
	}
	if got[1] != filepath.Join(home, "w") {
		t.Errorf("~ 未展开：第二项 = %q", got[1])
	}
}
