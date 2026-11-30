package services

import (
	"context"
	"strings"

	"github.com/HanoCode/CachePal/internal/core/identity"
	"github.com/HanoCode/CachePal/internal/core/scan"
)

// childKeySep 分隔规则 ID 与子项路径。文件路径中不会出现 U+001F 控制字符，
// 因此可以安全地作为分隔符。前端 lib/selectionKeys.ts 使用同样的格式。
const childKeySep = "\x1f"

// ChildKey 生成子项的选择键：规则 ID + 分隔符 + 绝对路径。
func ChildKey(ruleID, path string) string {
	return ruleID + childKeySep + path
}

// ChildDTO 是明细页中一层子项的展示数据。
type ChildDTO struct {
	Key       string `json:"key"`
	RuleID    string `json:"ruleId"`
	Path      string `json:"path"`
	Name      string `json:"name"`
	IsDir     bool   `json:"isDir"`
	SizeBytes int64  `json:"sizeBytes"`
	ItemCount int    `json:"itemCount"`
}

// childRef 是扫描列出时登记的子项快照。清理只信任这里的记录，
// 不信任前端回传的路径、大小或 identity。
type childRef struct {
	ruleID string
	child  scan.Child
}

// findCandidate 在扫描结果中按规则 ID 查找候选。
func findCandidate(plan *scan.Plan, ruleID string) *scan.Candidate {
	if plan == nil {
		return nil
	}
	for i := range plan.Candidates {
		if plan.Candidates[i].RuleID == ruleID {
			return &plan.Candidates[i]
		}
	}
	return nil
}

// ListChildren 只读地列出某个规则下每个路径的直接子项。结果同时登记到服务端快照，
// 之后清理子项键时只接受这里登记过的路径。
func (t *TaskService) ListChildren(ruleID string) []ChildDTO {
	ctx := t.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	out := []ChildDTO{}

	t.mu.Lock()
	cand := findCandidate(t.lastPlan, ruleID)
	t.mu.Unlock()
	if cand == nil {
		return out
	}

	policy := newPolicy()
	seen := map[string]bool{}
	refs := map[string]childRef{}
	for _, root := range cand.Paths {
		kids, err := scan.ListChildren(ctx, policy, root)
		if err != nil {
			continue
		}
		for _, k := range kids {
			if seen[k.Path] {
				continue
			}
			seen[k.Path] = true
			key := ChildKey(ruleID, k.Path)
			refs[key] = childRef{ruleID: ruleID, child: k}
			out = append(out, ChildDTO{
				Key:       key,
				RuleID:    ruleID,
				Path:      k.Path,
				Name:      k.Name,
				IsDir:     k.IsDir,
				SizeBytes: k.SizeBytes,
				ItemCount: k.ItemCount,
			})
		}
	}

	t.mu.Lock()
	if t.childRefs == nil {
		t.childRefs = map[string]childRef{}
	}
	for k, v := range refs {
		t.childRefs[k] = v
	}
	t.mu.Unlock()
	return out
}

// childCandidate 把一条已登记的子项包装成候选，走与整条规则相同的执行闸门。
// 风险、归属（vetoer）与 hook 都继承自父规则，因此拆分到子项不会绕过任何检查。
func childCandidate(parent scan.Candidate, k scan.Child) scan.Candidate {
	return scan.Candidate{
		RuleID:      parent.RuleID,
		Name:        parent.Name + " · " + k.Name,
		Risk:        parent.Risk,
		Kind:        parent.Kind,
		Paths:       []string{k.Path},
		SizeBytes:   k.SizeBytes,
		ItemCount:   k.ItemCount,
		Regenerable: parent.Regenerable,
		Impact:      parent.Impact,
		HookName:    parent.HookName,
		Identity:    []identity.FileIdentity{k.Identity},
		Category:    parent.Category,
		Vendor:      parent.Vendor,
	}
}

// selectedFromChildKeys 解析子项键。只接受已登记的键；若父规则已被整条勾选，
// 则跳过子项，避免同一份数据被清理两次。
func (t *TaskService) selectedFromChildKeys(plan *scan.Plan, keys []string, wholeRules map[string]bool) []scan.Candidate {
	t.mu.Lock()
	defer t.mu.Unlock()
	var out []scan.Candidate
	for _, key := range keys {
		ref, ok := t.childRefs[key]
		if !ok || wholeRules[ref.ruleID] {
			continue
		}
		parent := findCandidate(plan, ref.ruleID)
		if parent == nil {
			continue
		}
		out = append(out, childCandidate(*parent, ref.child))
	}
	return out
}

// isChildKey 判断选择键是否为子项键。
func isChildKey(key string) bool {
	return strings.Contains(key, childKeySep)
}
