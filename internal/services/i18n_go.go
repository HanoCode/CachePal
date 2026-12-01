package services

import "fmt"

// goStrings 是 Go 侧用户可见文案（托盘、系统通知、错误信息）的中英对照。
// 值为 [中文, 英文]；带 %s / %d 的文案由 trText 按参数格式化。
// 与前端 frontend/src/lib/i18n.ts 分开维护：Go 端没有 React，无法复用前端字典。
var goStrings = map[string][2]string{
	"tray.open":               {"打开 CachePal", "Open CachePal"},
	"tray.quit":               {"退出 CachePal", "Quit CachePal"},
	"notify.cleanDone":        {"清理完成", "Cleanup finished"},
	"notify.cleanFailed":      {"清理完成（有失败项）", "Cleanup finished (with failures)"},
	"notify.freed":            {"已释放 %s", "Freed %s"},
	"notify.failedCount":      {" · %d 项失败", " · %d failed"},
	"notify.lowDiskTitle":     {"磁盘空间不足", "Low disk space"},
	"notify.lowDiskBody":      {"可用 %s，低于阈值 %d GB，建议清理缓存", "%s free, below the %d GB threshold. Consider cleaning caches."},
	"notify.autoScanTitle":    {"发现可清理缓存", "Reclaimable caches found"},
	"notify.autoScanBody":     {"可回收 %s，打开 CachePal 确认后清理", "%s can be reclaimed. Open CachePal to confirm and clean."},
	"notify.autoCleanBody":    {"自动清理已释放 %s（已移入回收站，可撤销）", "Automatic cleanup freed %s (moved to trash, reversible)"},
	"err.customRule":          {"自定义规则 %s 解析失败: %v", "Custom rule %s failed to parse: %v"},
	"err.emptyPath":           {"路径为空", "Empty path"},
	"err.rescanRequired":      {"请先重新扫描，再清理上次结果", "Please rescan before cleaning saved results"},
	"disk.system":             {"系统盘", "System disk"},
	"update.noPending":        {"没有可安装的更新", "No update is ready to install"},
	"update.installedNoStart": {"新版本已安装，但无法自动启动，请手动打开 CachePal：%s", "The new version is installed but could not start automatically. Open CachePal manually: %s"},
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

// localizeDiskLabel 把仪表盘磁盘标签按语言转换；非内置标签原样返回（如卷名）。
func localizeDiskLabel(label, lang string) string {
	if label == "系统盘" {
		return trText(lang, "disk.system")
	}
	return label
}
