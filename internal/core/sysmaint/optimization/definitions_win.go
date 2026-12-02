package optimization

// WindowsDefinitions 是 Windows 平台可读写、可逆的用户级（HKCU）优化目录。
// 全部使用当前用户注册表项，不需要管理员权限；"恢复默认"由 winSpec.def 保证，
// 不依赖备份。系统服务与电源计划等需管理员的操作刻意不纳入：无法在非 Windows
// 环境实机验证，且误改服务启动类型会影响系统稳定性。
var WindowsDefinitions = []Item{
	{ID: "win.explorer.show-file-extensions", Category: Productivity, Risk: Standard, RequiresRestart: true, Name: "显示文件扩展名", Description: "在资源管理器中显示已知文件类型的扩展名，避免伪装文件"},
	{ID: "win.explorer.show-hidden-files", Category: Productivity, Risk: Standard, RequiresRestart: true, Name: "显示隐藏文件", Description: "显示标记为隐藏的项目，便于排查应用数据"},
	{ID: "win.explorer.show-protected-os-files", Category: Productivity, Risk: Caution, RequiresRestart: true, Name: "显示受保护的系统文件", Description: "同时显示系统属性文件，误删可能影响系统，请谨慎"},
	{ID: "win.explorer.show-full-path-in-title", Category: Productivity, Risk: Standard, RequiresRestart: true, Name: "标题栏显示完整路径", Description: "在资源管理器标题栏显示当前目录完整路径"},
	{ID: "win.explorer.expand-to-current-folder", Category: Productivity, Risk: Standard, RequiresRestart: true, Name: "导航窗格展开到当前文件夹", Description: "打开资源管理器时自动定位当前目录"},
	{ID: "win.explorer.launch-to-this-pc", Category: Productivity, Risk: Standard, RequiresRestart: true, Name: "资源管理器打开到此电脑", Description: "打开文件资源管理器时直接进入此电脑而不是主页"},
	{ID: "win.explorer.show-all-folders-nav", Category: Productivity, Risk: Caution, RequiresRestart: true, Name: "导航窗格显示所有文件夹", Description: "显示完整目录树，包含回收站与控制面板等项"},
	{ID: "win.explorer.disable-recent-files", Category: Privacy, Risk: Standard, RequiresRestart: true, Name: "不显示最近使用的文件", Description: "不在快速访问中记录最近打开的文件"},
	{ID: "win.taskbar.hide-search-box", Category: Productivity, Risk: Standard, RequiresRestart: true, Name: "隐藏任务栏搜索框", Description: "释放任务栏空间，搜索仍可通过开始菜单使用"},
	{ID: "win.taskbar.hide-task-view-button", Category: Productivity, Risk: Standard, RequiresRestart: true, Name: "隐藏任务视图按钮", Description: "精简任务栏，虚拟桌面仍可用快捷键切换"},
	{ID: "win.taskbar.hide-widgets", Category: Productivity, Risk: Standard, RequiresRestart: true, Name: "隐藏任务栏小组件", Description: "关闭小组件入口，减少后台内容拉取"},
	{ID: "win.taskbar.disable-animations", Category: Performance, Risk: Standard, RequiresRestart: true, Name: "关闭任务栏动画", Description: "减少任务栏过渡动画，界面反馈更直接"},
	{ID: "win.taskbar.disable-snap-assist", Category: Productivity, Risk: Standard, RequiresRestart: true, Name: "关闭贴靠建议", Description: "窗口贴靠后不再提示继续排列其他窗口"},
	{ID: "win.taskbar.disable-app-launch-tracking", Category: Privacy, Risk: Standard, RequiresRestart: true, Name: "不跟踪应用启动", Description: "不在开始菜单中显示最常用应用列表"},
	{ID: "win.visual.disable-transparency", Category: Performance, Risk: Standard, Name: "关闭透明效果", Description: "减少窗口与任务栏的合成开销"},
	{ID: "win.visual.dark-apps", Category: Appearance, Risk: Standard, Name: "应用使用深色模式", Description: "将应用主题切换为深色，不改变系统主题"},
	{ID: "win.visual.disable-window-animations", Category: Performance, Risk: Standard, RequiresRestart: true, Name: "关闭窗口最小化动画", Description: "减少窗口打开、关闭与最小化时的动画"},
	{ID: "win.privacy.disable-advertising-id", Category: Privacy, Risk: Standard, Name: "关闭广告 ID", Description: "阻止应用使用跨应用广告标识符"},
	{ID: "win.privacy.disable-tailored-experiences", Category: Privacy, Risk: Standard, Name: "关闭个性化体验", Description: "不根据诊断数据提供个性化建议与内容"},
	{ID: "win.privacy.disable-activity-feed", Category: Privacy, Risk: Caution, Name: "关闭活动历史记录", Description: "不再收集本机活动历史，时间线功能会不可用"},
	{ID: "win.privacy.disable-location", Category: Privacy, Risk: Caution, Name: "拒绝应用访问位置", Description: "拒绝当前用户的应用获取位置信息"},
	{ID: "win.power.disable-screen-saver", Category: Performance, Risk: Standard, Name: "关闭屏幕保护程序", Description: "空闲时不启动屏保，不影响显示器关闭计时"},
	{ID: "win.power.require-password-on-wake", Category: Privacy, Risk: Standard, Name: "唤醒后需要密码", Description: "从屏保或睡眠恢复时要求重新验证身份"},
}

// winValueKind 是注册表值的类型；目录只使用 DWORD 与 REG_SZ 两种。
type winValueKind string

const (
	winDWord  winValueKind = "dword"
	winString winValueKind = "string"
)

// winScalar 是一个注册表标量；按 winValueKind 只使用 d 或 s 其中一个字段。
type winScalar struct {
	d uint32
	s string
}

// winSpec 描述一项设置的取值位置与两个稳定状态：
//   - optimized：勾选「优化」时写入的值；
//   - def：系统出厂默认值，勾选「恢复默认」时写回。
//
// key 是 HKCU 下的相对路径，不含根键。
type winSpec struct {
	key       string
	value     string
	kind      winValueKind
	optimized winScalar
	def       winScalar
}

const (
	winExplorerAdvanced = `Software\Microsoft\Windows\CurrentVersion\Explorer\Advanced`
	winPersonalize      = `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`
	winPrivacy          = `Software\Microsoft\Windows\CurrentVersion\Privacy`
	winDesktop          = `Control Panel\Desktop`
)

func winDWORD(key, name string, optimized, def uint32) winSpec {
	return winSpec{key: key, value: name, kind: winDWord, optimized: winScalar{d: optimized}, def: winScalar{d: def}}
}

func winSZ(key, name, optimized, def string) winSpec {
	return winSpec{key: key, value: name, kind: winString, optimized: winScalar{s: optimized}, def: winScalar{s: def}}
}

// winSettings 与 WindowsDefinitions 一一对应；Apply 只接受此表中的 ID，
// 防止前端提交任意注册表路径或值名（fail-closed）。
var winSettings = map[string]winSpec{
	"win.explorer.show-file-extensions":        winDWORD(winExplorerAdvanced, "HideFileExt", 0, 1),
	"win.explorer.show-hidden-files":           winDWORD(winExplorerAdvanced, "Hidden", 1, 2),
	"win.explorer.show-protected-os-files":     winDWORD(winExplorerAdvanced, "ShowSuperHidden", 1, 0),
	"win.explorer.show-full-path-in-title":     winDWORD(winExplorerAdvanced, "FullPath", 1, 0),
	"win.explorer.expand-to-current-folder":    winDWORD(winExplorerAdvanced, "NavPaneExpandToCurrentFolder", 1, 0),
	"win.explorer.launch-to-this-pc":           winDWORD(winExplorerAdvanced, "LaunchTo", 1, 2),
	"win.explorer.show-all-folders-nav":        winDWORD(winExplorerAdvanced, "NavPaneShowAllFolders", 1, 0),
	"win.explorer.disable-recent-files":        winDWORD(winExplorerAdvanced, "Start_TrackDocs", 0, 1),
	"win.taskbar.hide-search-box":              winDWORD(`Software\Microsoft\Windows\CurrentVersion\Search`, "SearchboxTaskbarMode", 0, 1),
	"win.taskbar.hide-task-view-button":        winDWORD(winExplorerAdvanced, "ShowTaskViewButton", 0, 1),
	"win.taskbar.hide-widgets":                 winDWORD(winExplorerAdvanced, "TaskbarDa", 0, 1),
	"win.taskbar.disable-animations":           winDWORD(winExplorerAdvanced, "TaskbarAnimations", 0, 1),
	"win.taskbar.disable-snap-assist":          winDWORD(winExplorerAdvanced, "SnapAssist", 0, 1),
	"win.taskbar.disable-app-launch-tracking":  winDWORD(winExplorerAdvanced, "Start_TrackProgs", 0, 1),
	"win.visual.disable-transparency":          winDWORD(winPersonalize, "EnableTransparency", 0, 1),
	"win.visual.dark-apps":                     winDWORD(winPersonalize, "AppsUseLightTheme", 0, 1),
	"win.visual.disable-window-animations":     winSZ(`Control Panel\Desktop\WindowMetrics`, "MinAnimate", "0", "1"),
	"win.privacy.disable-advertising-id":       winDWORD(`Software\Microsoft\Windows\CurrentVersion\AdvertisingInfo`, "Enabled", 0, 1),
	"win.privacy.disable-tailored-experiences": winDWORD(winPrivacy, "TailoredExperiencesWithDiagnosticDataEnabled", 0, 1),
	"win.privacy.disable-activity-feed":        winDWORD(winPrivacy, "EnableActivityFeed", 0, 1),
	"win.privacy.disable-location":             winSZ(`Software\Microsoft\Windows\CurrentVersion\CapabilityAccessManager\ConsentStore\location`, "Value", "Deny", "Allow"),
	"win.power.disable-screen-saver":           winSZ(winDesktop, "ScreenSaveActive", "0", "1"),
	"win.power.require-password-on-wake":       winSZ(winDesktop, "ScreenSaverIsSecure", "1", "0"),
}
