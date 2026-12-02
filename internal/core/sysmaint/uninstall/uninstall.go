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
	"runtime"
	"strings"
)

// App 是一个已安装应用。
type App struct {
	Name          string `json:"name"`
	Path          string `json:"path"` // .app 绝对路径
	BundleID      string `json:"bundleId"`
	Version       string `json:"version"`
	InstalledAt   string `json:"installedAt,omitempty"`
	LastUsedAt    string `json:"lastUsedAt,omitempty"`
	SizeBytes     int64  `json:"sizeBytes,omitempty"`   // 惰性统计，清单阶段可空
	IconDataURL   string `json:"iconDataUrl,omitempty"` // 受限尺寸的应用图标 Data URL
	Running       bool   `json:"running"`               // 正在运行（卸载被拒绝）
	RunningKnown  bool   `json:"runningKnown"`          // false 表示运行状态查询失败
	MetadataError string `json:"metadataError,omitempty"`
	// UninstallMode 描述该条目是否能由 CachePal 直接移入回收站。
	// guide_only 仅展示系统官方卸载入口，禁止把安装目录当作可清理路径。
	UninstallMode   string `json:"uninstallMode"`
	InstallSource   string `json:"installSource,omitempty"`
	Publisher       string `json:"publisher,omitempty"`
	InstallLocation string `json:"installLocation,omitempty"`
	// RegistryKey 是 Windows 注册表 Uninstall 子键名（PSChildName），
	// 用于与 winget 的 PackageIdentifier 精确比对；其他平台为空。
	RegistryKey string `json:"registryKey,omitempty"`
	// UninstallCommand 是 Windows 注册表 UninstallString / QuietUninstallString 的原始命令。
	// json:"-" 保证它不会下发到前端：卸载命令只能由后端按稳定扫描结果构造。
	UninstallCommand string `json:"-"`
	// Description 应用简介：由 ResolveDescription 计算得出
	//（平台自带描述 → 人工中文库 → 软件信息库）。仅供展示，不参与卸载判定。
	Description string `json:"description,omitempty"`
	// PlistDescription 是应用自带（Info.plist 的 NSHumanReadableDescription）的原始文本。
	// 与 Description 分开保存，让 ResolveDescription 能判断「平台是否真有描述」，
	// 而不会把已解析过的结果误当成平台原文。
	PlistDescription string `json:"plistDescription,omitempty"`
	// DescriptionSource 标注 Description 的来源：plist / curated / upstream / empty。
	DescriptionSource string `json:"descriptionSource,omitempty"`
	// CatalogMatch 是命中的上游记录标识（cask token / winget 包 ID），空表示未命中。
	CatalogMatch   string   `json:"catalogMatch,omitempty"`
	UninstallGuide []string `json:"uninstallGuide,omitempty"`
	CanUninstall   bool     `json:"canUninstall"`
}

// ScanReport 描述应用发现过程，避免把失败误报成空结果。
type ScanReport struct {
	Roots           []string `json:"roots"`
	VisitedRoots    int      `json:"visitedRoots"`
	Discovered      int      `json:"discovered"`
	SkippedMetadata int      `json:"skippedMetadata"`
	Errors          []string `json:"errors,omitempty"`
}

// Leftover 是一条发现的残留。
type Leftover struct {
	Path       string `json:"path"`
	Location   string `json:"location"` // 所在目录类别（Preferences/Caches/...）
	Kind       string `json:"kind"`     // bundle（精确 bundle ID 匹配）| name（名称变体）| group（Group Containers）| catalog（上游声明）
	Confidence string `json:"confidence"`
	Reason     string `json:"reason"`
}

// CatalogLeftoverKind 标识「上游软件信息库声明」的残留路径。
// 与本地推断的 Kind 区分开，供 AutoSelect 与前端决定默认勾选。
const CatalogLeftoverKind = "catalog"

// AutoSelect 报告一条残留是否应在卸载确认页默认勾选。
//
// 只有上游声明的路径（catalog）默认不勾选：第三方数据在经 safety 复核前
// 不应获得比本地推断更高的信任级别。其余种类保持旧版本「默认全选」的
// 行为，不因为引入第三方数据而改变既有交互。
func AutoSelect(l Leftover) bool {
	return l.Kind != CatalogLeftoverKind
}

// ErrUnsupported 无平台实现时返回。
var ErrUnsupported = fmt.Errorf("uninstall: not supported on this platform")

// runtimeGOOS 是 runtime.GOOS 的窄封装，便于测试替换。
var runtimeGOOS = func() string { return runtime.GOOS }

// PlatformSupported 报告当前构建是否提供真实的应用清单扫描器。
func PlatformSupported() bool {
	return runtime.GOOS == "darwin" || runtime.GOOS == "windows" || runtime.GOOS == "linux"
}

// SiblingIndex 将一次应用扫描结果转为 Bundle ID -> 安装路径索引。
func SiblingIndex(apps []App) map[string][]string {
	index := make(map[string][]string)
	for _, app := range apps {
		id := strings.ToLower(strings.TrimSpace(app.BundleID))
		if id != "" {
			index[id] = append(index[id], app.Path)
		}
	}
	return index
}

// HasSibling reports whether the same Bundle ID has another installation.
func HasSibling(index map[string][]string, bundleID, excluding string) bool {
	for _, path := range index[strings.ToLower(strings.TrimSpace(bundleID))] {
		if path != excluding {
			return true
		}
	}
	return false
}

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
