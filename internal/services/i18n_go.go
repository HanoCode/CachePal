package services

import "fmt"

// goStrings 是 Go 侧用户可见文案（托盘、系统通知、错误信息）的中英对照。
// 值为 [中文, 英文]；带 %s / %d 的文案由 trText 按参数格式化。
// 与前端 frontend/src/lib/i18n.ts 分开维护：Go 端没有 React，无法复用前端字典。
var goStrings = map[string][2]string{
	"tray.open":                {"打开 CachePal", "Open CachePal"},
	"tray.quit":                {"退出 CachePal", "Quit CachePal"},
	"tray.noScan":              {"尚未扫描 · 打开后开始扫描", "Not scanned yet · open to start"},
	"tray.reclaimAt":           {"可回收 %s · 上次扫描 %s", "Reclaimable %s · scanned %s"},
	"tray.disk":                {"磁盘 %s  可用 %s / 共 %s", "Disk %s  %s free of %s"},
	"tray.diskNoMetrics":       {"磁盘容量已隐藏（可在设置开启）", "Disk usage hidden (enable in Settings)"},
	"tray.justNow":             {"刚刚", "just now"},
	"tray.minutesAgo":          {"%d 分钟前", "%d min ago"},
	"tray.hoursAgo":            {"%d 小时前", "%d h ago"},
	"tray.daysAgo":             {"%d 天前", "%d d ago"},
	"tray.scan":                {"开始扫描", "Start scan"},
	"tray.hub":                 {"缓存汇总", "Cache overview"},
	"tray.history":             {"清理历史", "Cleanup history"},
	"tray.cleanSelected":       {"一键清理选中项", "Clean selected items"},
	"tray.scanning":            {"扫描中 %s %d%% · %d/%d 项", "Scanning %s %d%% · %d/%d rules"},
	"tray.scanningWait":        {"扫描中 · 准备中…", "Scanning · preparing…"},
	"notify.cleanDone":         {"清理完成", "Cleanup finished"},
	"notify.cleanFailed":       {"清理完成（有失败项）", "Cleanup finished (with failures)"},
	"notify.freed":             {"已释放 %s", "Freed %s"},
	"notify.failedCount":       {" · %d 项失败", " · %d failed"},
	"notify.lowDiskTitle":      {"磁盘空间不足", "Low disk space"},
	"notify.lowDiskBody":       {"可用 %s，低于阈值 %d GB，建议清理缓存", "%s free, below the %d GB threshold. Consider cleaning caches."},
	"notify.lowDiskAttributed": {"可用 %s，低于阈值 %d GB；近期增长主要来自 %s", "%s free, below the %d GB threshold; recent growth mainly from %s"},
	"notify.autoScanTitle":     {"发现可清理缓存", "Reclaimable caches found"},
	"notify.autoScanBody":      {"可回收 %s，打开 CachePal 确认后清理", "%s can be reclaimed. Open CachePal to confirm and clean."},
	"notify.autoCleanBody":     {"自动清理已释放 %s（已移入回收站，可撤销）", "Automatic cleanup freed %s (moved to trash, reversible)"},
	"err.customRule":           {"自定义规则 %s 解析失败: %v", "Custom rule %s failed to parse: %v"},
	"err.emptyPath":            {"路径为空", "Empty path"},
	"err.rescanRequired":       {"请先重新扫描，再清理上次结果", "Please rescan before cleaning saved results"},
	"disk.system":              {"系统盘", "System disk"},
	"update.noPending":         {"没有可安装的更新", "No update is ready to install"},
	"update.installedNoStart":  {"新版本已安装，但无法自动启动，请手动打开 CachePal：%s", "The new version is installed but could not start automatically. Open CachePal manually: %s"},
}

// langOf 把设置里的语言码归一为 "en" 或 "zh"；未设置或非英文一律中文。
func langOf(st *Settings) string {
	if st != nil && st.Language == "en" {
		return "en"
	}
	return "zh"
}

// langOfSettings 从设置服务读取当前语言，服务为空时使用中文。
func langOfSettings(ss *SettingsService) string {
	if ss == nil {
		return "zh"
	}
	return langOf(&Settings{Language: ss.LoadSettings().Language})
}

// trText 按语言取文案；带参数时用 fmt.Sprintf 格式化。缺键时返回键本身，便于发现遗漏。
func trText(lang, key string, args ...any) string {
	pair, ok := goStrings[key]
	if !ok {
		return key
	}
	out := pair[0]
	if lang == "en" {
		out = pair[1]
	}
	if len(args) == 0 {
		return out
	}
	return fmt.Sprintf(out, args...)
}

// UILabel 供 package app 取界面文案（托盘菜单等），按设置语言解析。
func UILabel(ss *SettingsService, key string) string {
	return trText(langOfSettings(ss), key)
}

// LangFor 返回设置对应的语言码（"zh"/"en"），供托盘状态行拼接相对时间等文案。
func LangFor(ss *SettingsService) string {
	return langOfSettings(ss)
}

// SettingBool 按名读取布尔设置项。供 package app 与 sysmaint 服务做开关判断，
// 避免每个调用方都反序列化完整 Settings；未知键返回 false（fail-closed）。
func SettingBool(ss *SettingsService, key string) bool {
	if ss == nil {
		return false
	}
	// path 为空时 LoadSettings 直接返回默认值——托盘在 app.go 里总是拿到
	// ServiceStartup 配好路径的同一实例，测试里则可通过 ServiceStartup 指向临时目录。
	st := ss.LoadSettings()
	switch key {
	case "sysmaintMetrics":
		return st.SysmaintMetrics
	case "sysmaintProcess":
		return st.SysmaintProcess
	case "sysmaintStartup":
		return st.SysmaintStartup
	case "sysmaintUninstall":
		return st.SysmaintUninstall
	case "sysmaintRegistry":
		return st.SysmaintRegistry
	case "sysmaintContextMenu":
		return st.SysmaintContextMenu
	case "sysmaintSlim":
		return st.SysmaintSlim
	case "sysmaintDisk":
		return st.SysmaintDisk
	default:
		return false
	}
}

// TrText 按语言码格式化用户可见文案；参数与 goStrings 中的 %s/%d 对应。
func TrText(lang, key string, args ...any) string {
	return trText(lang, key, args...)
}

// localizeDiskLabel 把仪表盘磁盘标签按语言转换；非内置标签原样返回（如卷名）。
func localizeDiskLabel(label, lang string) string {
	if label == "系统盘" {
		return trText(lang, "disk.system")
	}
	return label
}
