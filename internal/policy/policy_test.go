package policy

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/HanoCode/CachePal/internal/core/rule"
	"github.com/HanoCode/CachePal/internal/core/safety"
	"github.com/HanoCode/CachePal/internal/core/scan"
)

// mkCache 在 home 下创建 ~/Library/Caches/<name> 并返回其路径。
func mkCache(t *testing.T, home, name string) string {
	t.Helper()
	dir := filepath.Join(home, "Library", "Caches", name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// cand 构造一个指定风险与路径的候选。
func cand(id string, risk rule.Risk, paths ...string) scan.Candidate {
	return scan.Candidate{RuleID: id, Risk: risk, Paths: paths, SizeBytes: 1}
}

// TestNonSelectableRisksSkipped 验证不可选风险即使授予能力也被跳过。
func TestNonSelectableRisksSkipped(t *testing.T) {
	home := t.TempDir()
	a := New(safety.NewPolicy(home, nil, nil, false), map[Capability]bool{CapDeleteSensitive: true})
	cands := []scan.Candidate{
		cand("p", rule.RiskProtected, mkCache(t, home, "P")),
		cand("u", rule.RiskUnknown, mkCache(t, home, "U")),
		cand("m", rule.RiskMeasureOnly, mkCache(t, home, "M")),
	}
	ok, skipped := a.AuthorizeAll(cands, true)
	if len(ok) != 0 {
		t.Fatalf("不可选风险不应被放行: %+v", ok)
	}
	if len(skipped) != 3 {
		t.Fatalf("应有 3 项被跳过，实际 %d", len(skipped))
	}
}

// TestSensitiveNeedsBothConfirmAndGrant 验证 sensitive 必须同时满足显式确认与能力授予。
func TestSensitiveNeedsBothConfirmAndGrant(t *testing.T) {
	home := t.TempDir()
	dir := mkCache(t, home, "Sess")
	sp := safety.NewPolicy(home, nil, nil, false)
	c := cand("s", rule.RiskSensitive, dir)

	cases := []struct {
		name    string
		granted bool
		confirm bool
		want    bool
	}{
		{"无确认无授予", false, false, false},
		{"有授予无确认", true, false, false},
		{"有确认无授予", false, true, false},
		{"确认且授予", true, true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := New(sp, map[Capability]bool{CapDeleteSensitive: tc.granted})
			ok, _ := a.AuthorizeAll([]scan.Candidate{c}, tc.confirm)
			if got := len(ok) == 1; got != tc.want {
				t.Errorf("放行 = %v，期望 %v", got, tc.want)
			}
		})
	}
}

// TestProtectedFilenameDenied 验证受保护文件名（safety.Judge 的 VerdictDenied）会拒绝候选。
func TestProtectedFilenameDenied(t *testing.T) {
	home := t.TempDir()
	dir := mkCache(t, home, "Creds")
	f := filepath.Join(dir, "auth.json")
	if err := os.WriteFile(f, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := New(safety.NewPolicy(home, nil, nil, false), nil)
	ok, skipped := a.AuthorizeAll([]scan.Candidate{cand("c", rule.RiskSafe, f)}, false)
	if len(ok) != 0 || len(skipped) != 1 {
		t.Fatalf("受保护文件名应被拒绝: ok=%d skipped=%d", len(ok), len(skipped))
	}
}

// TestProtectedExtensionDenied 验证受保护模型扩展名（如 .safetensors）被拒绝。
func TestProtectedExtensionDenied(t *testing.T) {
	home := t.TempDir()
	dir := mkCache(t, home, "Models")
	f := filepath.Join(dir, "model.safetensors")
	if err := os.WriteFile(f, []byte("w"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := New(safety.NewPolicy(home, nil, nil, false), nil)
	ok, _ := a.AuthorizeAll([]scan.Candidate{cand("m", rule.RiskSafe, f)}, false)
	if len(ok) != 0 {
		t.Fatal("受保护模型扩展名应被拒绝")
	}
}

// TestProtectedPathDenied 验证位于受保护目录下的路径被 CheckAll 拒绝。
func TestProtectedPathDenied(t *testing.T) {
	home := t.TempDir()
	keep := mkCache(t, home, "Keep")
	sp := safety.NewPolicy(home, []string{keep}, nil, false)
	a := New(sp, nil)
	ok, _ := a.AuthorizeAll([]scan.Candidate{cand("k", rule.RiskSafe, filepath.Join(keep, "x"))}, false)
	if len(ok) != 0 {
		t.Fatal("受保护目录下的路径应被拒绝")
	}
}

// TestSymlinkDenied 验证符号链接在 AllowSymlinks=false 时被拒绝。
func TestSymlinkDenied(t *testing.T) {
	home := t.TempDir()
	target := mkCache(t, home, "Real")
	link := filepath.Join(home, "Library", "Caches", "Link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	a := New(safety.NewPolicy(home, nil, nil, false), nil)
	ok, _ := a.AuthorizeAll([]scan.Candidate{cand("l", rule.RiskSafe, link)}, false)
	if len(ok) != 0 {
		t.Fatal("符号链接应被拒绝")
	}
}

// TestRecentlyModifiedNotBlocked 记录当前行为：最近修改（VerdictNeedsReview）不拒绝候选。
// 默认勾选是否受影响属于 todo 中待验证的问题，此处不改变其行为。
func TestRecentlyModifiedNotBlocked(t *testing.T) {
	home := t.TempDir()
	dir := mkCache(t, home, "Recent")
	a := New(safety.NewPolicy(home, nil, nil, false), nil)
	ok, _ := a.AuthorizeAll([]scan.Candidate{cand("r", rule.RiskConfirm, dir)}, false)
	if len(ok) != 1 {
		t.Fatal("最近修改的项不应因 recency 被拒绝")
	}
}

// TestNilSafetySkipsPathChecks 验证 safety 为 nil 时只做能力与风险判定。
func TestNilSafetySkipsPathChecks(t *testing.T) {
	a := New(nil, nil)
	ok, _ := a.AuthorizeAll([]scan.Candidate{cand("n", rule.RiskSafe, "/nonexistent/x")}, false)
	if len(ok) != 1 {
		t.Fatal("safety 为 nil 时安全项应放行")
	}
}

// TestNewCopiesGrants 验证 New 复制授权集合，调用方之后的修改不影响 Authorizer。
func TestNewCopiesGrants(t *testing.T) {
	g := map[Capability]bool{CapDeleteSensitive: true}
	a := New(nil, g)
	delete(g, CapDeleteSensitive)
	if !a.Granted(CapDeleteSensitive) {
		t.Error("授权集合应被复制，外部删除不应生效")
	}
}
