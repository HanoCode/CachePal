package services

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
}

// ListRules 返回当前生效的全部规则（内置 + 自定义目录）。只读：不做测量，也不改变扫描配置。
func (t *TaskService) ListRules() []RuleDTO {
	reg, err := t.loadRegistry()
	if err != nil || reg == nil {
		return []RuleDTO{}
	}
	out := make([]RuleDTO, 0, len(reg.Rules))
	for _, r := range reg.Rules {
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
		})
	}
	return out
}
