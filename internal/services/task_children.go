package services

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/HanoCode/CachePal/internal/core/identity"
	"github.com/HanoCode/CachePal/internal/core/rule"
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
	ruleID     string
	child      scan.Child
	generation uint64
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

// listCandidate 返回用于列出子项的最小候选：优先本次扫描的计划；进程重启后
// 计划为空，回退到启动恢复时缓存的上次扫描结果（含规则路径与风险）。
func (t *TaskService) listCandidate(ruleID string) *scan.Candidate {
	if c := findCandidate(t.lastPlan, ruleID); c != nil {
		return c
	}
	for _, src := range t.lastSummary.Sources {
		for _, item := range src.Items {
			if item.ID != ruleID {
				continue
			}
			return &scan.Candidate{
				RuleID: ruleID,
				Risk:   rule.Risk(item.Risk),
				Paths:  item.Paths,
			}
		}
	}
	return nil
}

// pathWithin reports whether p is root itself or a descendant of root.
// Both paths are expected to be absolute and cleaned by the caller.
func pathWithin(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	if err != nil {
		return false
	}
	return rel == "." || (!strings.HasPrefix(rel, ".."+string(os.PathSeparator)) && rel != ".." && !filepath.IsAbs(rel))
}

// ListChildren 只读地列出某个规则下每个路径的直接子项。dirPath 为空时列出每条
// 候选路径下的一层；非空时只列出该目录下的一层，供明细页逐级下钻。
// 只有候选根路径或先前登记过的目录子项能被下钻，前端无法凭空指定任意路径。
// 结果同时登记到服务端快照，之后清理子项键时只接受这里登记过的路径。
func (t *TaskService) ListChildren(ruleID, dirPath string) []ChildDTO {
	ctx := t.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	out := []ChildDTO{}

	t.mu.Lock()
	cand := t.listCandidate(ruleID)
	if cand == nil {
		t.mu.Unlock()
		return out
	}
	generation := t.scanGeneration
	listPolicy := t.lastPolicy
	roots := cand.Paths
	if dirPath != "" {
		if !filepath.IsAbs(dirPath) {
			t.mu.Unlock()
			return out
		}
		clean := filepath.Clean(dirPath)
		inScope := false
		for _, root := range cand.Paths {
			if pathWithin(filepath.Clean(root), clean) {
				inScope = true
				break
			}
		}
		// 必须是候选根本身，或先前登记过的目录子项（逐级下钻，不跳跃）。
		allowed := false
		if inScope {
			for _, root := range cand.Paths {
				if clean == filepath.Clean(root) {
					allowed = true
					break
				}
			}
			if !allowed {
				for _, ref := range t.childRefs {
					if ref.ruleID == ruleID && ref.child.IsDir && filepath.Clean(ref.child.Path) == clean {
						allowed = true
						break
					}
				}
			}
		}
		if !allowed {
			t.mu.Unlock()
			return out
		}
		roots = []string{clean}
	}
	t.mu.Unlock()

	policy := listPolicy
	if policy == nil {
		policy = newPolicy()
	}
	seen := map[string]bool{}
	refs := map[string]childRef{}
	for _, root := range roots {
		var kids []scan.Child
		var err error
		if cand.Selectable() && !cand.Risk.NeedsSecondConfirm() {
			kids, err = scan.ListChildren(ctx, policy, root)
		} else {
			// 不可清理项与需二次确认的 measure_only 项：跳过模型权重等受保护
			// 扩展名过滤，让模型权重文件可见以便用户了解占用来源；路径级保护
			// 仍在 scan.ListChildrenForMeasure 内执行。
			kids, err = scan.ListChildrenForMeasure(ctx, policy, root)
		}
		if err != nil {
			continue
		}
		for _, k := range kids {
			if seen[k.Path] {
				continue
			}
			seen[k.Path] = true
			key := ChildKey(ruleID, k.Path)
			refs[key] = childRef{ruleID: ruleID, child: k, generation: generation}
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
	if t.scanGeneration != generation {
		t.mu.Unlock()
		return []ChildDTO{}
	}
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
	executePaths := []string{k.Path}
	if len(parent.Command) > 0 {
		executePaths = []string{}
	}
	return scan.Candidate{
		RuleID:            parent.RuleID,
		Name:              parent.Name + " · " + k.Name,
		Risk:              parent.Risk,
		Kind:              parent.Kind,
		Paths:             []string{k.Path},
		PathMode:          rule.PathModeWhole,
		ExecutePaths:      executePaths,
		Command:           append([]string(nil), parent.Command...),
		SizeBytes:         k.SizeBytes,
		ItemCount:         k.ItemCount,
		Regenerable:       parent.Regenerable,
		Impact:            parent.Impact,
		RebuildCost:       parent.RebuildCost,
		RebuildCostNote:   parent.RebuildCostNote,
		RequiresNetwork:   parent.RequiresNetwork,
		Shared:            parent.Shared,
		AffectsLoginState: parent.AffectsLoginState,
		PostCleanHint:     parent.PostCleanHint,
		NoPathDelete:      parent.NoPathDelete,
		HookName:          parent.HookName,
		Identity:          []identity.FileIdentity{k.Identity},
		Category:          parent.Category,
		Vendor:            parent.Vendor,
		Guide:             parent.Guide,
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
