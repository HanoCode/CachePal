//go:build darwin

package optimization

import "testing"

// TestSettingsCoverDefinitions 验证目录中每项设置在 darwin 平台文件中都有取值定义，
// 且值的类型与设置声明的类型一致，避免扫描时静默标记为不可用。
func TestSettingsCoverDefinitions(t *testing.T) {
	for _, def := range Definitions {
		spec, ok := settings[def.ID]
		if !ok {
			t.Errorf("%s: 缺少 darwin 取值定义", def.ID)
			continue
		}
		if spec.domain == "" || spec.key == "" {
			t.Errorf("%s: domain 与 key 不得为空", def.ID)
		}
		if spec.recommended == nil {
			t.Errorf("%s: 推荐值不得为 nil", def.ID)
			continue
		}
		if spec.recommended.kind != spec.kind {
			t.Errorf("%s: 推荐值类型 %q 与设置类型 %q 不一致", def.ID, spec.recommended.kind, spec.kind)
		}
		if spec.defaultValue != nil && spec.defaultValue.kind != spec.kind {
			t.Errorf("%s: 默认值类型 %q 与设置类型 %q 不一致", def.ID, spec.defaultValue.kind, spec.kind)
		}
		if spec.disabled != nil && spec.disabled.kind != spec.kind {
			t.Errorf("%s: 关闭值类型 %q 与设置类型 %q 不一致", def.ID, spec.disabled.kind, spec.kind)
		}
	}
}
