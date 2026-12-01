package policy

import (
	"os"
	"path/filepath"
	"strings"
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

// TestNoPathDeleteRejected 验证系统级禁删项即使完成 measure_only 二次确认，
// 授权层也一律跳过（WinSxS / 特权包存储只能走官方命令）。
func TestNoPathDeleteRejected(t *testing.T) {
	home := t.TempDir()
	c := cand("sys-winsxs", rule.RiskMeasureOnly, mkCache(t, home, "W"))
	c.NoPathDelete = true
	c.ConfirmedMeasureOnly = true
	a := New(safety.NewPolicy(home, nil, nil, nil, false), nil)
	ok, skipped := a.AuthorizeAll([]scan.Candidate{c}, false)
	if len(ok) != 0 || len(skipped) != 1 {
		t.Fatalf("no_path_delete 应被拒绝: ok=%+v skipped=%+v", ok, skipped)
	}
}

// TestNonSelectableRisksSkipped 验证不可选风险即使授予能力也被跳过。
func TestNonSelectableRisksSkipped(t *testing.T) {
	home := t.TempDir()
	a := New(safety.NewPolicy(home, nil, nil, nil, false), map[Capability]bool{CapDeleteSensitive: true})
	cands := []scan.Candidate{
		cand("p", rule.RiskProtected, mkCache(t, home, "P")),
		cand("u", rule.RiskUnknown, mkCache(t, home, "U")),
	}
	ok, skipped := a.AuthorizeAll(cands, true)
	if len(ok) != 0 {
		t.Fatalf("不可选风险不应被放行: %+v", ok)
	}
	if len(skipped) != 2 {
		t.Fatalf("应有 2 项被跳过，实际 %d", len(skipped))
	}
}

// TestMeasureOnlyNeedsSecondConfirm 验证 measure_only 未经二次确认被拒，
// 置位 ConfirmedMeasureOnly 后放行（走与敏感项相同的普通闸门）。
func TestMeasureOnlyNeedsSecondConfirm(t *testing.T) {
	home := t.TempDir()
	a := New(safety.NewPolicy(home, nil, nil, nil, false), nil)
	c := cand("m", rule.RiskMeasureOnly, mkCache(t, home, "M"))

	ok, skipped := a.AuthorizeAll([]scan.Candidate{c}, false)
	if len(ok) != 0 || len(skipped) != 1 {
		t.Fatalf("未确认的 measure_only 应被拒绝: ok=%+v skipped=%+v", ok, skipped)
	}

	c.ConfirmedMeasureOnly = true
	ok, skipped = a.AuthorizeAll([]scan.Candidate{c}, false)
	if len(ok) != 1 || len(skipped) != 0 {
		t.Fatalf("已二次确认的 measure_only 应放行: ok=%+v skipped=%+v", ok, skipped)
	}
}

// TestSensitiveGate 验证 sensitive 仅在 allowSensitive=true 时放行。
// 旧的两道确认（显式确认 + 能力授予）已合并为一个布尔参数：确认由调用方
// （settings.ConfirmPolicy / 前端敏感项确认流程）汇总后再传入。
func TestSensitiveGate(t *testing.T) {
	home := t.TempDir()
	dir := mkCache(t, home, "Sess")
	sp := safety.NewPolicy(home, nil, nil, nil, false)
	c := cand("s", rule.RiskSensitive, dir)

	cases := []struct {
		name           string
		allowSensitive bool
		want           bool
	}{
		{"未允许 sensitive", false, false},
		{"允许 sensitive", true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := New(sp, nil)
			ok, _ := a.AuthorizeAll([]scan.Candidate{c}, tc.allowSensitive)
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
	a := New(safety.NewPolicy(home, nil, nil, nil, false), nil)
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
	a := New(safety.NewPolicy(home, nil, nil, nil, false), nil)
	ok, _ := a.AuthorizeAll([]scan.Candidate{cand("m", rule.RiskSafe, f)}, false)
	if len(ok) != 0 {
		t.Fatal("受保护模型扩展名应被拒绝")
	}
}

// TestProtectedPathDenied 验证位于受保护目录下的路径被 CheckAll 拒绝。
func TestProtectedPathDenied(t *testing.T) {
	home := t.TempDir()
	keep := mkCache(t, home, "Keep")
	sp := safety.NewPolicy(home, []string{keep}, nil, nil, false)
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
	a := New(safety.NewPolicy(home, nil, nil, nil, false), nil)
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
	a := New(safety.NewPolicy(home, nil, nil, nil, false), nil)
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

// TestBudgetLimitsItems 验证项数预算：超限项进入 skipped 且原因标明预算。
func TestBudgetLimitsItems(t *testing.T) {
	a := NewWithBudget(nil, nil, Budget{MaxItems: 2})
	cands := []scan.Candidate{
		cand("a", rule.RiskSafe, "/tmp/a"),
		cand("b", rule.RiskSafe, "/tmp/b"),
		cand("c", rule.RiskSafe, "/tmp/c"),
	}
	ok, skipped := a.AuthorizeAll(cands, false)
	if len(ok) != 2 || len(skipped) != 1 {
		t.Fatalf("放行 %d 跳过 %d，期望 2/1", len(ok), len(skipped))
	}
	if skipped[0].RuleID != "c" || !strings.Contains(skipped[0].Reason, "预算") {
		t.Fatalf("跳过原因 = %+v", skipped[0])
	}
}

// TestBudgetLimitsBytes 验证体积预算按累加值记账。
func TestBudgetLimitsBytes(t *testing.T) {
	a := NewWithBudget(nil, nil, Budget{MaxBytes: 10})
	c1 := cand("a", rule.RiskSafe, "/tmp/a")
	c1.SizeBytes = 6
	c2 := cand("b", rule.RiskSafe, "/tmp/b")
	c2.SizeBytes = 6
	ok, skipped := a.AuthorizeAll([]scan.Candidate{c1, c2}, false)
	if len(ok) != 1 || len(skipped) != 1 {
		t.Fatalf("放行 %d 跳过 %d，期望 1/1", len(ok), len(skipped))
	}
}

// TestBudgetLimitsSensitive 验证敏感项单独计数，且不影响 safe 项放行。
func TestBudgetLimitsSensitive(t *testing.T) {
	a := NewWithBudget(nil, nil, Budget{MaxSensitive: 1})
	cands := []scan.Candidate{
		cand("s1", rule.RiskSensitive, "/tmp/s1"),
		cand("s2", rule.RiskSensitive, "/tmp/s2"),
		cand("safe", rule.RiskSafe, "/tmp/safe"),
	}
	ok, skipped := a.AuthorizeAll(cands, true)
	if len(ok) != 2 || len(skipped) != 1 || skipped[0].RuleID != "s2" {
		t.Fatalf("放行 %d 跳过 %+v，期望 safe+s1 放行、s2 跳过", len(ok), skipped)
	}
}
