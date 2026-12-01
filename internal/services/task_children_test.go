package services

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/HanoCode/CachePal/internal/core/rule"
	"github.com/HanoCode/CachePal/internal/core/scan"
)

func testPlan() *scan.Plan {
	return &scan.Plan{Candidates: []scan.Candidate{{
		RuleID: "r1",
		Name:   "R1",
		Risk:   rule.RiskSafe,
		Paths:  []string{"/x"},
	}}}
}

// TestPathWithin 验证下钻路径必须在候选根路径之内，阻止 ../ 越界。
func TestPathWithin(t *testing.T) {
	cases := []struct {
		root, p string
		want    bool
	}{
		{"/x/models", "/x/models/a", true},
		{"/x/models", "/x/models/a/b", true},
		{"/x/models", "/x/models", true},
		{"/x/models", "/x/models2/a", false},
		{"/x/models", "/x/models/../secret", false},
		{"/x/models", "/etc/passwd", false},
	}
	for _, c := range cases {
		if got := pathWithin(c.root, c.p); got != c.want {
			t.Errorf("pathWithin(%q, %q) = %v, want %v", c.root, c.p, got, c.want)
		}
	}
}

// TestListChildrenRejectsOutOfScopeDir 验证非线性下钻（未登记的目录/越界路径）返回空。
func TestListChildrenRejectsOutOfScopeDir(t *testing.T) {
	svc := &TaskService{lastPlan: testPlan()} // 候选路径 /x
	for _, p := range []string{"/etc", "/x/../etc", "relative/path"} {
		if got := svc.ListChildren("r1", p); len(got) != 0 {
			t.Errorf("ListChildren(%q) 应拒绝越界路径，实际 %+v", p, got)
		}
	}
}

// TestSelectedCandidatesRejectsUnlistedChildKey 验证前端无法凭空指定路径：
// 未经 ListChildren 登记的子项键必须被忽略。
func TestSelectedCandidatesRejectsUnlistedChildKey(t *testing.T) {
	svc := &TaskService{lastPlan: testPlan()}
	got := svc.selectedCandidates([]string{ChildKey("r1", "/etc/passwd")})
	if len(got) != 0 {
		t.Fatalf("未登记的子项键不应产生候选: %+v", got)
	}
}

// TestSelectedCandidatesSingleChild 验证已登记的子项键会生成只含该路径的候选，
// 并携带扫描时的 identity 快照。
func TestSelectedCandidatesSingleChild(t *testing.T) {
	svc := &TaskService{
		lastPlan: testPlan(),
		childRefs: map[string]childRef{
			ChildKey("r1", "/x/a"): {ruleID: "r1", child: scan.Child{Path: "/x/a", Name: "a", SizeBytes: 10}},
		},
	}
	got := svc.selectedCandidates([]string{ChildKey("r1", "/x/a")})
	if len(got) != 1 {
		t.Fatalf("应得到 1 个候选，实际 %d", len(got))
	}
	if len(got[0].Paths) != 1 || got[0].Paths[0] != "/x/a" {
		t.Fatalf("候选路径应只含 /x/a: %+v", got[0].Paths)
	}
	if len(got[0].Identity) != 1 {
		t.Fatalf("子项候选应携带一条 identity 快照")
	}
}

// TestSelectedCandidatesDedupesChildUnderWholeRule 验证父规则整条勾选时，
// 其下的子项键被忽略，避免重复清理。
func TestSelectedCandidatesDedupesChildUnderWholeRule(t *testing.T) {
	svc := &TaskService{
		lastPlan: testPlan(),
		childRefs: map[string]childRef{
			ChildKey("r1", "/x/a"): {ruleID: "r1", child: scan.Child{Path: "/x/a", Name: "a"}},
		},
	}
	got := svc.selectedCandidates([]string{"r1", ChildKey("r1", "/x/a")})
	if len(got) != 1 {
		t.Fatalf("应只得到整条规则 1 个候选，实际 %d", len(got))
	}
	if got[0].Paths[0] != "/x" {
		t.Fatalf("应为整条规则路径 /x，实际 %v", got[0].Paths)
	}
}

// TestChildCandidateInheritsParentRisk 验证子项候选继承父规则的风险：
// 父规则受保护时，其子项同样不可选，清理闸门会拒绝它。
func TestChildCandidateInheritsParentRisk(t *testing.T) {
	parent := scan.Candidate{RuleID: "p", Name: "P", Risk: rule.RiskProtected, Paths: []string{"/p"}}
	svc := &TaskService{
		lastPlan: &scan.Plan{Candidates: []scan.Candidate{parent}},
		childRefs: map[string]childRef{
			ChildKey("p", "/p/a"): {ruleID: "p", child: scan.Child{Path: "/p/a", Name: "a"}},
		},
	}
	got := svc.selectedCandidates([]string{ChildKey("p", "/p/a")})
	if len(got) != 1 {
		t.Fatalf("应得到 1 个子项候选，实际 %d", len(got))
	}
	if got[0].Selectable() {
		t.Fatalf("受保护父规则的子项不应可选")
	}
}

// TestListChildrenDrillDownAndCleanFile 验证逐级下钻：根层列出目录，子目录列出
// 具体文件；文件键登记后可被清理（measure_only 走同一套安全闸门）。
func TestListChildrenDrillDownAndCleanFile(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, "models")
	sub := filepath.Join(root, "aac6fef")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(sub, "model.bin")
	if err := os.WriteFile(f, make([]byte, 2048), 0o644); err != nil {
		t.Fatal(err)
	}

	ts, _ := wiredTask(t, home, nil)
	ts.lastPlan = &scan.Plan{Candidates: []scan.Candidate{{
		RuleID: "omlx-models", Name: "oMLX", Risk: rule.RiskConfirm,
		Paths: []string{root}, SizeBytes: 2048,
	}}}

	top := ts.ListChildren("omlx-models", "")
	if len(top) != 1 || top[0].Name != "aac6fef" || !top[0].IsDir {
		t.Fatalf("根层子项不正确: %+v", top)
	}
	deep := ts.ListChildren("omlx-models", sub)
	if len(deep) != 1 || deep[0].Name != "model.bin" || deep[0].IsDir {
		t.Fatalf("下钻子项不正确: %+v", deep)
	}
	res := ts.Clean([]string{deep[0].Key}, false)
	for _, item := range res.Results {
		if item.Status == "skipped" || item.Status == "failed" {
			t.Fatalf("文件清理失败: %+v", res.Results)
		}
	}
	if _, err := os.Stat(f); !os.IsNotExist(err) {
		t.Fatalf("文件未被删除: %v", err)
	}
}

// TestListChildrenFromRestoredSummary 验证启动恢复（无本次扫描计划）后，
// 仅测量项仍能按持久化的规则路径列出模型权重子项。
func TestListChildrenFromRestoredSummary(t *testing.T) {
	root := t.TempDir()
	model := filepath.Join(root, "weights.mlx")
	if err := os.WriteFile(model, make([]byte, 1024), 0o644); err != nil {
		t.Fatal(err)
	}
	ts := &TaskService{lastSummary: SummaryDTO{Sources: []SourceDTO{{
		Items: []ItemDTO{{ID: "omlx-models", Risk: string(rule.RiskMeasureOnly), Paths: []string{root}}},
	}}}}
	got := ts.ListChildren("omlx-models", "")
	if len(got) != 1 || got[0].Name != "weights.mlx" {
		t.Fatalf("启动恢复后应列出模型权重子项，得到 %+v", got)
	}
}
