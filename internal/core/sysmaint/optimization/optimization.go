// Package optimization 提供系统偏好设置的只读扫描与受控变更。
package optimization

import "runtime"

type Category string

const (
	Performance  Category = "performance"
	Productivity Category = "productivity"
	Privacy      Category = "privacy"
	Storage      Category = "storage"
	Appearance   Category = "appearance"
)

type Risk string

const (
	Standard Risk = "standard"
	Caution  Risk = "caution"
	High     Risk = "high"
)

type Target string

const (
	Optimized Target = "optimized"
	Default   Target = "default"
)

type Item struct {
	ID                string
	Category          Category
	Risk              Risk
	Name              string
	Description       string
	Optimized         bool
	Available         bool
	RequiresRestart   bool
	RequiresElevation bool
}

// Definitions 是跨平台稳定的设置目录；实际读写由平台文件完成。
// 目录与 macOS 参考实现对齐，覆盖 71 项偏好设置；风险语义只在此处定义。
var Definitions = []Item{
	{ID: "finder.show-extensions", Category: Productivity, Risk: Standard, RequiresRestart: true, Name: "显示所有文件扩展名", Description: "更容易识别文件真实类型，减少误操作"},
	{ID: "finder.show-path-bar", Category: Productivity, Risk: Standard, RequiresRestart: true, Name: "显示 Finder 路径栏", Description: "在窗口底部显示当前位置的完整层级"},
	{ID: "finder.show-status-bar", Category: Productivity, Risk: Standard, RequiresRestart: true, Name: "显示 Finder 状态栏", Description: "显示项目数量和剩余磁盘空间"},
	{ID: "finder.show-hidden-files", Category: Productivity, Risk: Standard, Name: "显示隐藏文件", Description: "在 Finder 中直接查看隐藏项目"},
	{ID: "finder.show-posix-path", Category: Productivity, Risk: Standard, RequiresRestart: true, Name: "Finder 标题显示完整路径", Description: "在窗口标题中显示当前文件夹的完整路径"},
	{ID: "finder.disable-animations", Category: Performance, Risk: Standard, RequiresRestart: true, Name: "减少 Finder 动画", Description: "减少窗口动画，让文件操作反馈更直接"},
	{ID: "finder.folders-first", Category: Productivity, Risk: Standard, RequiresRestart: true, Name: "文件夹优先排列", Description: "按名称排序时将文件夹保持在文件前面"},
	{ID: "finder.search-current-folder", Category: Productivity, Risk: Standard, RequiresRestart: true, Name: "默认搜索当前文件夹", Description: "从 Finder 发起搜索时优先限定当前目录"},
	{ID: "finder.disable-extension-warning", Category: Productivity, Risk: Standard, RequiresRestart: true, Name: "关闭扩展名更改提醒", Description: "重命名文件扩展名时不再二次询问"},
	{ID: "finder.show-hard-drives", Category: Productivity, Risk: Standard, RequiresRestart: true, Name: "在桌面显示内置磁盘", Description: "直接从桌面访问 Mac 内置磁盘"},
	{ID: "finder.show-external-drives", Category: Productivity, Risk: Standard, RequiresRestart: true, Name: "在桌面显示外接磁盘", Description: "连接外置硬盘后在桌面显示入口"},
	{ID: "finder.show-removable-media", Category: Productivity, Risk: Standard, RequiresRestart: true, Name: "在桌面显示可移动介质", Description: "在桌面显示 U 盘、光盘等可移动设备"},
	{ID: "finder.default-list-view", Category: Productivity, Risk: Standard, RequiresRestart: true, Name: "Finder 默认使用列表视图", Description: "打开未保存视图偏好的文件夹时使用列表布局"},
	{ID: "finder.folders-first-on-desktop", Category: Productivity, Risk: Standard, RequiresRestart: true, Name: "桌面文件夹优先排列", Description: "在桌面排序时将文件夹显示在文件前面"},
	{ID: "finder.enable-quit-menu", Category: Productivity, Risk: Standard, RequiresRestart: true, Name: "显示“退出 Finder”菜单", Description: "可从 Finder 菜单完整退出并按需重新打开"},
	{ID: "finder.remove-old-trash-items", Category: Storage, Risk: Caution, RequiresRestart: true, Name: "自动清理旧废纸篓项目", Description: "自动删除进入废纸篓超过 30 天的项目，删除后无法从废纸篓恢复"},
	{ID: "panels.expand-save", Category: Productivity, Risk: Standard, Name: "展开文件保存面板", Description: "保存文件时直接显示完整目录选择器"},
	{ID: "panels.expand-print", Category: Productivity, Risk: Standard, Name: "展开打印面板", Description: "打印时直接显示完整选项"},
	{ID: "desktop.prevent-network-ds-store", Category: Storage, Risk: Standard, RequiresRestart: true, Name: "不在网络磁盘写入 .DS_Store", Description: "减少共享目录中的 macOS 元数据文件"},
	{ID: "desktop.prevent-usb-ds-store", Category: Storage, Risk: Standard, RequiresRestart: true, Name: "不在 USB 磁盘写入 .DS_Store", Description: "减少移动磁盘中的 macOS 元数据文件"},
	{ID: "dock.auto-hide", Category: Appearance, Risk: Standard, RequiresRestart: true, Name: "自动隐藏 Dock", Description: "需要时再显示 Dock，扩大可用桌面空间"},
	{ID: "dock.minimize-to-application", Category: Appearance, Risk: Standard, RequiresRestart: true, Name: "窗口最小化到应用图标", Description: "避免 Dock 生成额外的窗口缩略图"},
	{ID: "dock.use-scale-effect", Category: Performance, Risk: Standard, RequiresRestart: true, Name: "使用缩放最小化效果", Description: "使用简洁的缩放动画替代神奇效果"},
	{ID: "mission-control.keep-space-order", Category: Productivity, Risk: Standard, RequiresRestart: true, Name: "保持桌面空间顺序", Description: "阻止系统按最近使用情况自动重排桌面"},
	{ID: "dock.hide-recent-apps", Category: Privacy, Risk: Standard, RequiresRestart: true, Name: "隐藏 Dock 最近应用", Description: "不在 Dock 末尾显示最近打开的应用"},
	{ID: "dock.disable-launch-animation", Category: Performance, Risk: Standard, RequiresRestart: true, Name: "关闭 Dock 启动动画", Description: "减少应用启动时的图标跳动动画"},
	{ID: "dock.show-only-open-apps", Category: Appearance, Risk: Standard, RequiresRestart: true, Name: "Dock 仅显示运行中应用", Description: "隐藏未运行的固定应用，让 Dock 更精简"},
	{ID: "dock.dim-hidden-apps", Category: Productivity, Risk: Standard, RequiresRestart: true, Name: "淡化已隐藏的应用图标", Description: "用半透明图标区分当前隐藏的应用"},
	{ID: "dock.remove-auto-hide-delay", Category: Performance, Risk: Standard, RequiresRestart: true, Name: "取消 Dock 自动隐藏延迟", Description: "启用自动隐藏时，让 Dock 在指针靠近后立即出现"},
	{ID: "dock.enable-magnification", Category: Appearance, Risk: Standard, RequiresRestart: true, Name: "启用 Dock 图标放大", Description: "指针经过 Dock 时放大附近的应用图标"},
	{ID: "mission-control.group-windows-by-app", Category: Productivity, Risk: Standard, RequiresRestart: true, Name: "按应用分组调度中心窗口", Description: "在调度中心将同一应用的窗口集中显示"},
	{ID: "window.disable-animations", Category: Performance, Risk: Standard, RequiresRestart: true, Name: "减少窗口动画", Description: "关闭部分窗口打开与关闭动画，让界面反馈更直接"},
	{ID: "window.close-app-windows", Category: Productivity, Risk: Standard, Name: "退出应用时关闭窗口", Description: "再次打开应用时不自动恢复上次保留的窗口"},
	{ID: "window.double-click-titlebar-minimize", Category: Appearance, Risk: Standard, Name: "双击标题栏最小化窗口", Description: "双击窗口标题栏时最小化，而不是放大窗口"},
	{ID: "screenshots.disable-shadow", Category: Appearance, Risk: Standard, Name: "截图不包含窗口阴影", Description: "窗口截图边缘更紧凑，文件通常更小"},
	{ID: "screenshots.use-png", Category: Appearance, Risk: Standard, Name: "截图使用 PNG", Description: "保持无损画质和透明背景"},
	{ID: "screenshots.disable-thumbnail", Category: Productivity, Risk: Standard, Name: "关闭截图悬浮缩略图", Description: "截图后立即保存，不等待右下角预览"},
	{ID: "keyboard.full-navigation", Category: Productivity, Risk: Standard, Name: "启用完整键盘导航", Description: "使用 Tab 键在更多界面控件之间移动"},
	{ID: "keyboard.fast-key-repeat", Category: Performance, Risk: Standard, Name: "加快按键重复速度", Description: "长按按键时更快连续输入字符"},
	{ID: "keyboard.short-repeat-delay", Category: Performance, Risk: Standard, Name: "缩短按键重复等待", Description: "长按按键后更快开始连续输入"},
	{ID: "keyboard.disable-press-and-hold", Category: Performance, Risk: Standard, Name: "长按按键直接重复输入", Description: "关闭重音字符面板，长按字母时连续输入"},
	{ID: "keyboard.use-standard-function-keys", Category: Productivity, Risk: Standard, Name: "F1–F12 作为标准功能键", Description: "直接使用标准功能键，按住 Fn 才控制亮度和音量"},
	{ID: "documents.save-locally", Category: Storage, Risk: Standard, Name: "新文稿默认保存到本机", Description: "保存新文稿时优先选择本机而不是 iCloud"},
	{ID: "printing.quit-after-finish", Category: Performance, Risk: Standard, Name: "打印完成后退出打印队列", Description: "没有待处理任务时自动关闭打印队列应用"},
	{ID: "safari.show-full-url", Category: Productivity, Risk: Standard, RequiresRestart: true, Name: "Safari 显示完整网址", Description: "在地址栏中始终显示当前网页的完整网址"},
	{ID: "safari.disable-safe-download-auto-open", Category: Privacy, Risk: Standard, RequiresRestart: true, Name: "禁止 Safari 自动打开下载", Description: "下载完成后不自动打开系统认为安全的文件"},
	{ID: "safari.show-status-bar", Category: Productivity, Risk: Standard, RequiresRestart: true, Name: "Safari 显示状态栏", Description: "悬停链接时在窗口底部显示目标地址"},
	{ID: "safari.enable-develop-menu", Category: Productivity, Risk: Standard, RequiresRestart: true, Name: "启用 Safari 开发菜单", Description: "显示网页检查、调试和缓存控制等开发工具"},
	{ID: "textedit.plain-text-default", Category: Productivity, Risk: Standard, RequiresRestart: true, Name: "文本编辑默认使用纯文本", Description: "新建“文本编辑”文稿时不自动使用富文本格式"},
	{ID: "photos.disable-auto-open", Category: Productivity, Risk: Standard, Name: "连接设备时不自动打开“照片”", Description: "连接相机、iPhone 或存储卡时不自动启动照片类应用"},
	{ID: "privacy.disable-personalized-ads", Category: Privacy, Risk: Standard, Name: "关闭 Apple 个性化广告", Description: "不允许 Apple 根据账户和使用情况提供个性化广告"},
	{ID: "sharing.disable-airdrop", Category: Privacy, Risk: Standard, RequiresRestart: true, Name: "关闭 AirDrop 接收", Description: "停止发现和接收附近设备通过 AirDrop 发送的内容"},
	{ID: "activity-monitor.show-all-processes", Category: Productivity, Risk: Standard, RequiresRestart: true, Name: "活动监视器显示所有进程", Description: "默认显示当前用户和系统运行的全部进程"},
	{ID: "app-store.enable-auto-updates", Category: Productivity, Risk: Standard, Name: "自动更新 App Store 应用", Description: "允许 App Store 自动安装已安装应用的可用更新"},
	{ID: "text.disable-auto-correct", Category: Productivity, Risk: Standard, Name: "关闭自动纠正", Description: "避免系统自动改写输入内容"},
	{ID: "text.disable-smart-quotes", Category: Productivity, Risk: Standard, Name: "关闭智能引号", Description: "输入时保留普通直引号"},
	{ID: "text.disable-smart-dashes", Category: Productivity, Risk: Standard, Name: "关闭智能破折号", Description: "输入时不自动替换连续连字符"},
	{ID: "text.disable-auto-capitalization", Category: Productivity, Risk: Standard, Name: "关闭自动大写", Description: "避免系统自动修改英文句首大小写"},
	{ID: "text.disable-period-substitution", Category: Productivity, Risk: Standard, Name: "关闭双空格自动句号", Description: "连续输入空格时不自动插入句号"},
	{ID: "finder.warn-before-empty-trash", Category: Productivity, Risk: Standard, Name: "清空废纸篓前确认", Description: "避免误清空仍需保留的文件"},
	{ID: "dock.spring-loading", Category: Productivity, Risk: Standard, RequiresRestart: true, Name: "拖放时自动打开目标", Description: "拖动项目并悬停时自动展开 Dock 文件夹或应用"},
	{ID: "dock.scroll-to-expose", Category: Productivity, Risk: Standard, RequiresRestart: true, Name: "在 Dock 图标上滚动显示窗口", Description: "向上滚动应用图标即可查看该应用的所有窗口"},
	{ID: "dock.fast-auto-hide-animation", Category: Performance, Risk: Standard, RequiresRestart: true, Name: "加快 Dock 自动隐藏动画", Description: "减少 Dock 显示和隐藏时的动画等待"},
	{ID: "safari.disable-search-suggestions", Category: Privacy, Risk: Standard, RequiresRestart: true, Name: "关闭 Safari 搜索建议", Description: "减少将输入内容发送给搜索建议服务"},
	{ID: "safari.disable-top-hit-preload", Category: Privacy, Risk: Standard, RequiresRestart: true, Name: "关闭 Safari 热门结果预载", Description: "避免在确认前预先加载搜索首选结果"},
	{ID: "text.disable-text-completion", Category: Productivity, Risk: Standard, Name: "关闭文本补全", Description: "避免系统自动补全正在输入的内容"},
	{ID: "text.disable-inline-predictions", Category: Privacy, Risk: Standard, Name: "关闭行内预测", Description: "不在光标后显示预测文本"},
	{ID: "sound.disable-volume-feedback", Category: Productivity, Risk: Standard, Name: "关闭音量调节反馈音", Description: "调节音量时不再播放提示音"},
	{ID: "time-machine.hide-new-disk-prompts", Category: Productivity, Risk: Standard, Name: "不提示将新磁盘用于备份", Description: "连接新磁盘时不再弹出 Time Machine 提示"},
	{ID: "security.require-password-after-sleep", Category: Privacy, Risk: Standard, Name: "唤醒后需要密码", Description: "从睡眠或屏幕保护程序恢复时要求验证身份"},
	{ID: "security.lock-immediately-after-sleep", Category: Privacy, Risk: Standard, Name: "唤醒后立即要求密码", Description: "从睡眠或屏幕保护程序恢复时不保留免验证时间"},
}

func Platform() string { return runtime.GOOS }

// Preset 是系统优化方案：unchanged 保持现状，smart 为智能推荐基线，
// performance / privacy 为聚焦方案（对应分类 + 少量跨类设置）。
// manual 仅用于前端表示用户手动调整，不经后端下发。
type Preset string

const (
	PresetUnchanged   Preset = "unchanged"
	PresetSmart       Preset = "smart"
	PresetPerformance Preset = "performance"
	PresetPrivacy     Preset = "privacy"
)

// IsPreset 判断 mode 是否为可下发的方案值。
func IsPreset(mode string) bool {
	switch Preset(mode) {
	case PresetUnchanged, PresetSmart, PresetPerformance, PresetPrivacy:
		return true
	}
	return false
}

// smartBaseline 是智能推荐基线：一键安全项 + 参考实现 SMART_EXTRAS 补充的
// 跨类实用项。custom 项除非列入基线，否则不进入任何预设，保持显式选择。
// 与 Definitions 同源维护，增删目录项时同步更新。
var smartBaseline = map[string]bool{
	"activity-monitor.show-all-processes":    true,
	"app-store.enable-auto-updates":          true,
	"desktop.prevent-network-ds-store":       true,
	"desktop.prevent-usb-ds-store":           true,
	"dock.spring-loading":                    true,
	"dock.hide-recent-apps":                  true,
	"dock.scroll-to-expose":                  true,
	"dock.use-scale-effect":                  true,
	"finder.default-list-view":               true,
	"finder.disable-extension-warning":       true,
	"finder.folders-first":                   true,
	"finder.folders-first-on-desktop":        true,
	"finder.search-current-folder":           true,
	"finder.show-extensions":                 true,
	"finder.show-external-drives":            true,
	"finder.show-hidden-files":               true,
	"finder.show-path-bar":                   true,
	"finder.show-posix-path":                 true,
	"finder.show-removable-media":            true,
	"finder.show-status-bar":                 true,
	"keyboard.full-navigation":               true,
	"mission-control.keep-space-order":       true,
	"panels.expand-print":                    true,
	"panels.expand-save":                     true,
	"photos.disable-auto-open":               true,
	"printing.quit-after-finish":             true,
	"privacy.disable-personalized-ads":       true,
	"safari.disable-safe-download-auto-open": true,
	"safari.disable-search-suggestions":      true,
	"safari.disable-top-hit-preload":         true,
	"safari.show-full-url":                   true,
	"safari.show-status-bar":                 true,
	"screenshots.disable-shadow":             true,
	"screenshots.disable-thumbnail":          true,
	"sound.disable-volume-feedback":          true,
	"text.disable-auto-capitalization":       true,
	"text.disable-auto-correct":              true,
	"text.disable-period-substitution":       true,
	"text.disable-smart-dashes":              true,
	"text.disable-smart-quotes":              true,
	// Windows 智能推荐基线：仅 HKCU 可逆的 Standard 项；高风险与需谨慎项
	// 不自动选入，聚焦方案仍按 Category 选入（与 macOS 目录同一套语义）。
	"win.explorer.show-file-extensions":        true,
	"win.explorer.show-hidden-files":           true,
	"win.explorer.show-full-path-in-title":     true,
	"win.explorer.expand-to-current-folder":    true,
	"win.taskbar.disable-animations":           true,
	"win.taskbar.disable-app-launch-tracking":  true,
	"win.visual.disable-transparency":          true,
	"win.visual.disable-window-animations":     true,
	"win.privacy.disable-advertising-id":       true,
	"win.privacy.disable-tailored-experiences": true,
	"win.power.require-password-on-wake":       true,
}

// focusedExtras 是聚焦方案在分类之外额外包含的跨类设置（对齐参考实现 FOCUSED_EXTRAS）。
var focusedExtras = map[Preset]map[string]bool{
	PresetPerformance: {"keyboard.disable-press-and-hold": true},
	PresetPrivacy:     {"sharing.disable-airdrop": true},
}

// PresetDraft 返回切换到方案后的期望状态：已优化项 ∪ 方案推荐项。
// 预设只增不减——不会关掉已生效的优化；不可用项与高风险项永不自动选入。
// 返回完整 ID 列表，前端草稿可直接采用。
func PresetDraft(items []Item, mode Preset) []string {
	desired := make([]string, 0, len(items))
	for _, item := range items {
		if !item.Available {
			continue
		}
		if item.Optimized || presetSelects(item, mode) {
			desired = append(desired, item.ID)
		}
	}
	return desired
}

// presetSelects 判断方案是否推荐启用尚未优化的项。
func presetSelects(item Item, mode Preset) bool {
	if item.Risk == High {
		return false
	}
	switch mode {
	case PresetSmart:
		return smartBaseline[item.ID]
	case PresetPerformance:
		return item.Category == Performance || focusedExtras[mode][item.ID]
	case PresetPrivacy:
		return item.Category == Privacy || focusedExtras[mode][item.ID]
	}
	return false
}
