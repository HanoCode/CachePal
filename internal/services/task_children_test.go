package services

import (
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
