package optimization

import "testing"

// TestDefinitionsUniqueIDs 验证目录 ID 唯一且非空，防止复制条目时遗漏修改。
func TestDefinitionsUniqueIDs(t *testing.T) {
	seen := map[string]bool{}
	for _, def := range Definitions {
		if def.ID == "" {
			t.Fatal("存在空 ID 的目录项")
		}
		if seen[def.ID] {
			t.Fatalf("目录项 ID 重复: %s", def.ID)
		}
		seen[def.ID] = true
	}
}

// TestDefinitionsFields 验证名称、描述与分类不缺省；风险只使用已定义的档位。
func TestDefinitionsFields(t *testing.T) {
	categories := map[Category]bool{
		Performance: true, Productivity: true, Privacy: true, Storage: true, Appearance: true,
	}
	risks := map[Risk]bool{Standard: true, Caution: true, High: true}
	for _, def := range Definitions {
		if def.Name == "" || def.Description == "" {
			t.Errorf("%s: 名称与描述不得为空", def.ID)
		}
		if !categories[def.Category] {
			t.Errorf("%s: 未知的分类 %q", def.ID, def.Category)
		}
		if !risks[def.Risk] {
			t.Errorf("%s: 未知的风险档位 %q", def.ID, def.Risk)
		}
	}
}

// TestSmartBaselineCoverage 验证智能推荐基线与聚焦方案引用的 ID 都存在于目录，
// 防止目录增删后预设静默失效。
func TestSmartBaselineCoverage(t *testing.T) {
	known := map[string]bool{}
	for _, def := range Definitions {
		known[def.ID] = true
	}
	for _, def := range WindowsDefinitions {
		known[def.ID] = true
	}
	for id := range smartBaseline {
		if !known[id] {
			t.Errorf("smartBaseline 引用了目录中不存在的项: %s", id)
		}
	}
	for mode, extras := range focusedExtras {
		if len(extras) == 0 {
			continue
		}
		for id := range extras {
			if !known[id] {
				t.Errorf("%s: focusedExtras 引用了目录中不存在的项: %s", mode, id)
			}
		}
	}
}

// TestPresetDraft 验证预设只增不减、排除不可用与高风险项、聚焦方案按分类选入。
func TestPresetDraft(t *testing.T) {
	items := []Item{
		{ID: "a.smart", Category: Productivity, Risk: Standard, Available: true, Optimized: false},
		{ID: "b.custom", Category: Productivity, Risk: Standard, Available: true, Optimized: false},
		{ID: "c.optimized", Category: Privacy, Risk: Standard, Available: true, Optimized: true},
		{ID: "d.unavailable", Category: Performance, Risk: Standard, Available: false},
		{ID: "e.perf", Category: Performance, Risk: Standard, Available: true},
		{ID: "f.privacy", Category: Privacy, Risk: Standard, Available: true},
		{ID: "g.focused-perf", Category: Productivity, Risk: Standard, Available: true},
		{ID: "h.focused-privacy", Category: Productivity, Risk: Standard, Available: true},
	}
	smartBaseline["a.smart"] = true
	smartBaseline["d.unavailable"] = true // 不可用项即使命中基线也不应选入
	smartBaseline["h.focused-privacy"] = true
	focusedExtras[PresetPerformance] = map[string]bool{"g.focused-perf": true}
	focusedExtras[PresetPrivacy] = map[string]bool{"h.focused-privacy": true}
	defer func() {
		delete(smartBaseline, "a.smart")
		delete(smartBaseline, "d.unavailable")
		delete(smartBaseline, "h.focused-privacy")
		focusedExtras = map[Preset]map[string]bool{
			PresetPerformance: {"keyboard.disable-press-and-hold": true},
			PresetPrivacy:     {"sharing.disable-airdrop": true},
		}
	}()

	toSet := func(ids []string) map[string]bool {
		out := map[string]bool{}
		for _, id := range ids {
			out[id] = true
		}
		return out
	}

	if got := PresetDraft(items, PresetUnchanged); len(got) != 1 || got[0] != "c.optimized" {
		t.Errorf("unchanged 应只保留已优化项，got %v", got)
	}
	smart := toSet(PresetDraft(items, PresetSmart))
	if !smart["a.smart"] || smart["b.custom"] || smart["d.unavailable"] {
		t.Errorf("smart 应含基线项、排除 custom 与不可用项，got %v", smart)
	}
	if !smart["c.optimized"] {
		t.Error("预设只增不减：已优化项应保留在期望状态中")
	}
	perf := toSet(PresetDraft(items, PresetPerformance))
	if !perf["e.perf"] || !perf["g.focused-perf"] || perf["f.privacy"] {
		t.Errorf("performance 应含分类项与聚焦补充项，got %v", perf)
	}
	priv := toSet(PresetDraft(items, PresetPrivacy))
	if !priv["f.privacy"] || !priv["h.focused-privacy"] || priv["e.perf"] {
		t.Errorf("privacy 应含分类项与聚焦补充项，got %v", priv)
	}
}

// TestHighRiskNeverSelected 验证高风险项不进入任何预设（仅用户显式勾选）。
func TestHighRiskNeverSelected(t *testing.T) {
	item := Item{ID: "x.high", Category: Performance, Risk: High, Available: true}
	smartBaseline[item.ID] = true
	focusedExtras[PresetPerformance] = map[string]bool{item.ID: true}
	defer func() {
		delete(smartBaseline, item.ID)
		focusedExtras = map[Preset]map[string]bool{
			PresetPerformance: {"keyboard.disable-press-and-hold": true},
			PresetPrivacy:     {"sharing.disable-airdrop": true},
		}
	}()
	if got := PresetDraft([]Item{item}, PresetSmart); len(got) != 0 {
		t.Errorf("高风险项不得进入 smart 预设，got %v", got)
	}
	if got := PresetDraft([]Item{item}, PresetPerformance); len(got) != 0 {
		t.Errorf("高风险项不得进入聚焦预设，got %v", got)
	}
}
