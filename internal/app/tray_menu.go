package app

import (
	"fmt"
	"strings"
	"time"

	"github.com/HanoCode/CachePal/internal/services"
)

// 托盘菜单状态行只使用原生菜单支持的纯文字；方块字符做迷你容量条，
// 对应前端 DiskSegmentsBar 的「已用占比」语义（不承诺可回收空间等于释放空间）。
const (
	trayBarFilled = "█"
	trayBarEmpty  = "░"
	trayBarCells  = 10
)

// traySize 把字节数压成托盘用的短文案：>=1 GB 保留 1 位小数，否则按 MB。
func traySize(b int64) string {
	const gb = 1024 * 1024 * 1024
	const mb = 1024 * 1024
	switch {
	case b >= gb:
		return fmt.Sprintf("%.1f GB", float64(b)/float64(gb))
	case b >= mb:
		return fmt.Sprintf("%.1f MB", float64(b)/float64(mb))
	default:
		return fmt.Sprintf("%d KB", b/1024)
	}
}

// trayRelativeTime 把扫描时间转成相对文案；scannedAt 为本地时间 "2006-01-02T15:04:05"。
// 解析失败或时间来自未来时返回空串，由调用方回退到「刚刚」。
func trayRelativeTime(scannedAt string, now time.Time, lang string) string {
	t, err := time.ParseInLocation("2006-01-02T15:04:05", scannedAt, time.Local)
	if err != nil || t.After(now) {
		return ""
	}
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return services.TrText(lang, "tray.justNow")
	case d < time.Hour:
		return services.TrText(lang, "tray.minutesAgo", int(d.Minutes()))
	case d < 24*time.Hour:
		return services.TrText(lang, "tray.hoursAgo", int(d.Hours()))
	default:
		return services.TrText(lang, "tray.daysAgo", int(d.Hours()/24))
	}
}

// trayStatusRows 返回托盘菜单顶部的两行只读状态：
//  1. 扫描中显示真实进度（done/total 来自 TaskService 的扫描回调）；否则显示
//     可回收空间 + 上次扫描时间（来自持久化的 LastScan）
//  2. 磁盘容量 + 已用占比方块条（来自 TaskService.Disk，不触发扫描）；
//     sysmaintMetrics 关闭时保留旧文案位置但只显示容量，不做刷新开销
//
// 纯函数，便于单测中英文案、无扫描态与扫描态；app.go 定时调用后 SetLabel 刷新。
func trayStatusRows(task *services.TaskService, settings *services.SettingsService, now time.Time, progress services.ScanProgressSnapshot) [2]string {
	lang := services.LangFor(settings)
	row1 := ""
	if progress.Active {
		if progress.Total <= 0 {
			row1 = services.TrText(lang, "tray.scanningWait")
		} else {
			pct := progress.Done * 100 / progress.Total
			if pct < 0 {
				pct = 0
			}
			if pct > 100 {
				pct = 100
			}
			filled := pct * trayBarCells / 100
			bar := strings.Repeat(trayBarFilled, filled) + strings.Repeat(trayBarEmpty, trayBarCells-filled)
			row1 = services.TrText(lang, "tray.scanning", bar, pct, progress.Done, progress.Total)
		}
	} else {
		summary := task.LastScan()
		row1 = services.TrText(lang, "tray.noScan")
		if summary.ScannedAt != "" {
			rel := trayRelativeTime(summary.ScannedAt, now, lang)
			if rel == "" {
				rel = services.TrText(lang, "tray.justNow")
			}
			row1 = services.TrText(lang, "tray.reclaimAt", traySize(summary.ReclaimableBytes), rel)
		}
	}

	disk := task.Disk()
	if !services.SettingBool(settings, "sysmaintMetrics") {
		// 仪表盘开关关闭：磁盘行退化为纯容量条（不查可用空间，文案保持旧位置）。
		return [2]string{row1, services.TrText(lang, "tray.diskNoMetrics")}
	}
	filled := 0
	if disk.TotalBytes > 0 {
		used := disk.TotalBytes - disk.FreeBytes
		if used < 0 {
			used = 0
		}
		filled = int(used * trayBarCells / disk.TotalBytes)
		if filled > trayBarCells {
			filled = trayBarCells
		}
	}
	bar := strings.Repeat(trayBarFilled, filled) + strings.Repeat(trayBarEmpty, trayBarCells-filled)
	row2 := services.TrText(lang, "tray.disk", bar, traySize(disk.FreeBytes), traySize(disk.TotalBytes))
	return [2]string{row1, row2}
}
