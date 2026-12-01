package services

import (
	"github.com/HanoCode/CachePal/internal/core/sysmaint/startup"
)

// StartupItemDTO 是一条启动项清单项（字段直通 core.Item）。
type StartupItemDTO struct {
	Label       string `json:"label"`
	Path        string `json:"path"`
	Program     string `json:"program"`
	RunAtLoad   bool   `json:"runAtLoad"`
	Loaded      bool   `json:"loaded"`
	Disabled    bool   `json:"disabled"`
	Source      string `json:"source"`      // user / system
	CanToggle   bool   `json:"canToggle"`   // 是否允许禁用/启用
	Unknown     bool   `json:"unknown"`     // 状态不可得（锁定操作）
	AppleSystem bool   `json:"appleSystem"` // com.apple.* / 系统程序
	IconDataURL string `json:"iconDataUrl,omitempty"`
	Arguments   string `json:"arguments,omitempty"`
	Kind        string `json:"kind"`
}

// StartupListDTO 是清单响应；Denied 表示开关未启用（fail-closed）。
type StartupListDTO struct {
	Denied bool             `json:"denied"`
	Items  []StartupItemDTO `json:"items"`
}

// StartupToggleDTO 是禁用/启用结果。
type StartupToggleDTO struct {
	Outcome string `json:"outcome"` // ok / denied / failed
	Message string `json:"message"`
}

// StartupService 提供开机启动项清单与禁用/启用（系统维护模块 M3）。
// 开关 sysmaintStartup 默认关；关闭时全部方法返回 Denied。
type StartupService struct {
	Settings *SettingsService
}

// List 返回启动项清单（macOS：LaunchAgents + launchctl 状态；Windows：只读三处来源）。
func (s *StartupService) List() StartupListDTO {
	if s.Settings == nil || !SettingBool(s.Settings, "sysmaintStartup") {
		return StartupListDTO{Denied: true}
	}
	items, err := startup.Scan()
	if err != nil {
		return StartupListDTO{Items: []StartupItemDTO{}}
	}
	out := make([]StartupItemDTO, 0, len(items))
	for _, it := range items {
		out = append(out, StartupItemDTO{
			Label:       it.Label,
			Path:        it.Path,
			Program:     it.Program,
			RunAtLoad:   it.RunAtLoad,
			Loaded:      it.Loaded,
			Disabled:    it.Disabled,
			Source:      string(it.Source),
			CanToggle:   it.CanToggle,
			Unknown:     it.Unknown,
			AppleSystem: it.AppleSystem,
			IconDataURL: it.IconDataURL,
			Arguments:   it.Arguments,
			Kind:        it.Kind,
		})
	}
	return StartupListDTO{Items: out}
}

// Toggle 禁用/启用一个启动项；enable=false 禁用、true 启用。
// core 层按 CanToggle / Unknown 锁定，services 层不再重复判定（单一真相在 core）。
func (s *StartupService) Toggle(label string, enable bool) StartupToggleDTO {
	if s.Settings == nil || !SettingBool(s.Settings, "sysmaintStartup") {
		return StartupToggleDTO{Outcome: "denied", Message: "启动项管理未启用"}
	}
	// 从清单按 label 找到目标：清单外的一律拒绝（对齐 skills 模式：清单外路径拒绝）。
	items, err := startup.Scan()
	if err != nil {
		return StartupToggleDTO{Outcome: "failed", Message: "无法获取启动项清单"}
	}
	var target *startup.Item
	for i := range items {
		if items[i].Label == label {
			target = &items[i]
			break
		}
	}
	if target == nil {
		return StartupToggleDTO{Outcome: "denied", Message: "启动项不在清单中，拒绝操作"}
	}
	var res startup.ToggleResult
	if enable {
		res = startup.Enable(*target)
	} else {
		res = startup.Disable(*target)
	}
	return StartupToggleDTO{Outcome: string(res.Outcome), Message: res.Message}
}
