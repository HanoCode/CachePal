// Package uninstall 提供应用卸载清单与残留发现（系统维护模块，docs/sysmaint-design.md §3.4）。
//
// 设计要点（对齐 dsh UninstallService）：
//   - bundle ID 精确匹配优先，名称变体仅用于少数人文名位置且要求 ≥5 字符非通用词；
//   - 12 类残留位置 + Group Containers（bundle ID 后缀匹配）；
//   - 兄弟安装位守卫：同一 bundle ID 在别处仍安装时，共享数据全部跳过，只移除 .app；
//   - 保护名单：系统应用、密码管理器、聊天/云盘数据不出现在可卸载清单；
//   - 运行中的应用拒绝卸载（与 dsh SafeTrasher.currentRunningBundleIDs 同语义）；
//   - 本包只做发现与判定，删除由 services 层经 clean 管线进回收站。
package uninstall

import (
	"fmt"
)

// App 是一个已安装应用。
type App struct {
	Name      string `json:"name"`
	Path      string `json:"path"` // .app 绝对路径
	BundleID  string `json:"bundleId"`
	Version   string `json:"version"`
	SizeBytes int64  `json:"sizeBytes,omitempty"` // 惰性统计，清单阶段可空
	Running   bool   `json:"running"`             // 正在运行（卸载被拒绝）
}

// Leftover 是一条发现的残留。
type Leftover struct {
	Path     string `json:"path"`
	Location string `json:"location"` // 所在目录类别（Preferences/Caches/...）
	Kind     string `json:"kind"`     // bundle（精确 bundle ID 匹配）| name（名称变体）| group（Group Containers）
}

// ErrUnsupported 无平台实现时返回。
var ErrUnsupported = fmt.Errorf("uninstall: not supported on this platform")

// ignoredOrphansKey 是用户标记为“始终忽略”的 bundle ID 集合。
// 通过 UserDefaults 持久化，跨扫描/会话保持。用于标记误判的残留，
// 使其下次扫描自动跳过。对应 PureMac ignoredOrphansKey 模式。
var ignoredOrphansKey = "cachepal_uninstall_ignored"

// protectedPrefixes 是完全保护的 bundle ID 前缀/全名（对齐 dsh ProtectionList
// fullyProtected 的精神：显式列出，不用 com.apple.* 一刀切——部分 Apple 应用
// 可正常卸载判定交给系统，这里只挡系统核心与敏感数据类）。
var protectedPrefixes = []string{
	// Apple 系统核心（显式列出，不做 com.apple.* 全禁）
	"com.apple.finder", "com.apple.dock", "com.apple.systemuiserver",
	"com.apple.loginwindow", "com.apple.Safari", "com.apple.keychainaccess",
	"com.apple.Terminal", "com.apple.systempreferences", "com.apple.mail",
	"com.apple.MobileSMS", "com.apple.Notes", "com.apple.Photos",
	"com.apple.reminders", "com.apple.iCal", "com.apple.AddressBook",
	// 密码管理器 / 凭据
	"com.1password.1password", "com.bitwarden.desktop", "com.lastpass.LastPass",
	"org.keepassxc.keepassxc",
	// 聊天 / 云盘（数据在共享容器里，卸载应用本体也不该自动带走数据）
	"com.tencent.xinWeChat", "com.tencent.QQ", "com.alibaba.DingTalk",
	"com.ss.lark", "com.apple.sharing", "com.google.drive",
}

// genericNameWords 是名称变体匹配的黑名单：通用词不生成变体，防误伤。
var genericNameWords = map[string]bool{
	"app": true, "application": true, "tool": true, "tools": true,
	"client": true, "server": true, "setup": true, "update": true,
	"updater": true, "installer": true, "uninstaller": true,
	"helper": true, "launch": true,
	"browser": true, "editor": true, "player": true, "manager": true,
}

// genericLocations 是 bundle ID 精确匹配的 11 类残留位置（对齐 dsh candidatePairs）。
var genericLocations = []struct{ Dir, Suffix string }{
	{"Library/HTTPStorages", ""},
	{"Library/Cookies", ".binarycookies"},
	{"Library/Application Scripts", ""},
	{"Library/Containers", ""},
	{"Library/Saved Application State", ".savedState"},
	{"Library/Preferences", ".plist"},
	{"Library/LaunchAgents", ".plist"},
	{"Library/Application Support", ""},
	{"Library/Caches", ""},
	{"Library/Logs", ""},
	{"Library/WebKit", ""},
}

// variantLocations 是名称变体允许的三类位置（dsh 同款收缩）。
var variantLocations = []string{
	"Library/Application Support",
	"Library/Caches",
	"Library/Logs",
}
