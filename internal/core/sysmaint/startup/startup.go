// Package startup 提供开机启动项清单与禁用/启能力（系统维护模块，docs/sysmaint-design.md §3.3）。
//
// 设计要点：
//   - macOS：仅用户级 ~/Library/LaunchAgents 可操作；系统级 /Library/LaunchAgents
//     只读展示（需要管理员权限，CachePal 不做提权写）。禁用经 launchctl disable
//     持久化到 disabled db，重启后保持；不删除 plist、不 unload 用户数据。
//   - Windows：只读列出 HKCU Run / HKLM Run / 启动文件夹三处；HKLM 标记系统级。
//   - com.apple.* 前缀与系统路径程序只读，操作按钮在 DTO 层被 CanToggle=false 锁定。
package startup

import (
	"fmt"
)

// Source 表示启动项来源。
type Source string

const (
	SourceUser   Source = "user"   // 用户级，可切换
	SourceSystem Source = "system" // 系统级，只读
)

// Item 是一个启动项（字段对齐 dsh StartupItem + 保守锁定语义）。
type Item struct {
	Label       string `json:"label"`                 // launchd label / Run 值名
	Path        string `json:"path"`                  // plist 路径 / 注册表值位置
	Program     string `json:"program"`               // Program / ProgramArguments[0] / Run 命令
	RunAtLoad   bool   `json:"runAtLoad"`             // 登录即运行
	Loaded      bool   `json:"loaded"`                // 当前已加载（launchctl list 命中）
	Disabled    bool   `json:"disabled"`              // 在 disabled db 中
	Source      Source `json:"source"`                // user / system
	CanToggle   bool   `json:"canToggle"`             // 是否允许禁用/启用（user 且非系统程序）
	Unknown     bool   `json:"unknown"`               // launchctl 状态不可得（fail-closed，锁定操作）
	AppleSystem bool   `json:"appleSystem,omitempty"` // com.apple.* / 系统路径程序
	IconDataURL string `json:"iconDataUrl,omitempty"` // 程序图标，读取失败时为空
	Arguments   string `json:"arguments,omitempty"`   // 启动参数（不含程序本身）
	Kind        string `json:"kind"`                  // 后台服务 / 登录项 / 启动文件夹
}

// ToggleOutcome 分类禁用/启用动作的结果。
type ToggleOutcome string

const (
	ToggleOK     ToggleOutcome = "ok"
	ToggleDenied ToggleOutcome = "denied" // 系统级 / Unknown 锁定 / com.apple.*
	ToggleFailed ToggleOutcome = "failed"
)

// ToggleResult 是一次禁用/启用的结果；OK=false 时 Message 给出用户可见原因。
type ToggleResult struct {
	Outcome ToggleOutcome
	Message string
}

// ErrUnsupported 无平台实现时返回。
var ErrUnsupported = fmt.Errorf("startup: not supported on this platform")
