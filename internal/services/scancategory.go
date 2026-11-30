package services

import "github.com/HanoCode/CachePal/internal/core/rule"

// applyCategoryScope 按设置里勾选的分类裁剪规则集；未勾选的分类不参与扫描。
// ScanCategories 为空时视为不限制，避免误配置导致扫描结果恒为空。
func (t *TaskService) applyCategoryScope(reg *rule.Registry) *rule.Registry {
	st := t.settings()
	if st == nil || len(st.ScanCategories) == 0 {
		return reg
	}
	allowed := make(map[string]bool, len(st.ScanCategories))
	for _, c := range st.ScanCategories {
		allowed[c] = true
	}
	rules := reg.Rules[:0]
	for _, r := range reg.Rules {
		if allowed[r.EffectiveCategory()] {
			rules = append(rules, r)
		}
	}
	reg.Rules = rules
	gens := reg.Generic[:0]
	for _, g := range reg.Generic {
		cat := g.Category
		if cat == "" {
			cat = "other"
		}
		if allowed[cat] {
			gens = append(gens, g)
		}
	}
	reg.Generic = gens
	return reg
}
