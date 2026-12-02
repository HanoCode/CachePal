package optimization

import (
	"strings"
	"testing"
)

// Windows 目录与读写规格必须一一对应，且字段完整——防止新增条目漏写 spec。
func TestWindowsDefinitionsCoveredBySpecs(t *testing.T) {
	seen := map[string]bool{}
	for _, d := range WindowsDefinitions {
		if d.ID == "" || seen[d.ID] {
			t.Fatalf("重复或空 ID: %q", d.ID)
		}
		seen[d.ID] = true
		if d.Name == "" || d.Description == "" {
			t.Fatalf("%s 缺少名称或描述", d.ID)
		}
		switch d.Category {
		case Performance, Productivity, Privacy, Storage, Appearance:
		default:
			t.Fatalf("%s 未知分类 %q", d.ID, d.Category)
		}
		switch d.Risk {
		case Standard, Caution, High:
		default:
			t.Fatalf("%s 未知风险 %q", d.ID, d.Risk)
		}
		if _, ok := winSettings[d.ID]; !ok {
			t.Fatalf("%s 缺少 winSettings 定义", d.ID)
		}
		if smartBaseline[d.ID] && d.Risk == High {
			t.Fatalf("高风险项 %s 不应进入智能基线", d.ID)
		}
	}
	for id := range winSettings {
		if !seen[id] {
			t.Fatalf("winSettings 中的 %s 不在目录中", id)
		}
	}
	// 跨平台目录 ID 不得冲突（预设按 ID 索引）。
	for _, d := range Definitions {
		if seen[d.ID] {
			t.Fatalf("Windows 目录 ID 与 macOS 目录冲突: %s", d.ID)
		}
	}
}

func TestWindowsSpecsHaveDistinctStates(t *testing.T) {
	for id, spec := range winSettings {
		if spec.optimized == spec.def {
			t.Fatalf("%s 的优化值与默认值相同，无法回滚", id)
		}
		if spec.key == "" || spec.value == "" {
			t.Fatalf("%s 缺少注册表路径或值名", id)
		}
		if spec.kind != winDWord && spec.kind != winString {
			t.Fatalf("%s 未知值类型 %q", id, spec.kind)
		}
		if strings.HasPrefix(spec.key, "HKCU\\") || strings.HasPrefix(spec.key, "HKLM\\") {
			t.Fatalf("%s 的 key 不应包含根键", id)
		}
	}
}

// 预设只增不减：高风险项永不自动选入，智能方案在 Windows 目录上有非空结果。
func TestWindowsPresetDraftOnlyAdds(t *testing.T) {
	items := make([]Item, len(WindowsDefinitions))
	copy(items, WindowsDefinitions)
	for i := range items {
		items[i].Available = true
	}
	draft := PresetDraft(items, PresetSmart)
	if len(draft) == 0 {
		t.Fatal("Windows 智能方案应至少选入若干项")
	}
	for _, id := range draft {
		for _, d := range WindowsDefinitions {
			if d.ID == id && d.Risk == High {
				t.Fatalf("高风险项 %s 被自动选入", id)
			}
		}
	}
}
