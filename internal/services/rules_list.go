package services

import "github.com/HanoCode/CachePal/internal/core/rule"

// RuleDTO 是规则明细页展示用的单条规则摘要。
type RuleDTO struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Category      string   `json:"category"`
	Impact        string   `json:"impact"`
	ImpactWarning string   `json:"impactWarning,omitempty"`
	Paths         []string `json:"paths"`
	Risk          string   `json:"risk"`
	Guide         []string `json:"guide,omitempty"`
	NoPathDelete  bool     `json:"noPathDelete"`
	// Source 为 builtin（内置规则）或 custom（自定义规则目录下的规则）。
	// 内置优先；仅在 allowBuiltinRuleEdit 开启时，同 ID 的自定义规则才会覆盖内置规则。
	Source string `json:"source"`
	// Modified 表示该内置规则存在本地覆盖文件（开关关闭时可能尚未生效）。
	Modified bool `json:"modified"`
}

// ListRules 返回当前生效的全部规则（内置 + 自定义目录）。只读：不做测量，也不改变扫描配置。
func (t *TaskService) ListRules() []RuleDTO {
	reg, err := t.loadRegistry()
	if err != nil || reg == nil {
		return []RuleDTO{}
	}
	// 内置规则来自 embed，按 ID 判定来源；启用的远程包规则标记为 pack。
	builtin := map[string]bool{}
	if b, err := rule.LoadBuiltin(); err == nil {
		for _, r := range b.Rules {
			builtin[r.ID] = true
		}
	}
	packs := map[string]bool{}
	if p, _ := enabledPackRegistry(); p != nil {
		for _, r := range p.Rules {
			packs[r.ID] = true
		}
	}
	allowOverride := t.settings() != nil && t.settings().AllowBuiltinRuleEdit
	out := make([]RuleDTO, 0, len(reg.Rules))
	for _, r := range reg.Rules {
		source := "custom"
		if packs[r.ID] && (!builtin[r.ID] || allowOverride) {
			source = "pack"
		} else if builtin[r.ID] {
			source = "builtin"
		}
		out = append(out, RuleDTO{
			ID:            r.ID,
			Name:          r.Name,
			Category:      r.EffectiveCategory(),
			Impact:        r.Impact,
			ImpactWarning: r.ImpactWarning,
			Paths:         r.Paths,
			Risk:          string(r.Risk),
			Guide:         append([]string(nil), r.Guide...),
			NoPathDelete:  r.NoPathDelete,
			Source:        source,
			Modified:      source == "builtin" && hasRuleOverride(t.settings(), r.ID),
		})
	}
	return out
}
