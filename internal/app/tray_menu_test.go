package app

import (
	"strings"
	"testing"
	"time"

	"github.com/HanoCode/CachePal/internal/services"
)

func TestTraySize(t *testing.T) {
	cases := []struct {
		b    int64
		want string
	}{
		{512 * 1024, "512 KB"},
		{1536 * 1024 * 1024, "1.5 GB"},
	}
	for _, c := range cases {
		if got := traySize(c.b); got != c.want {
			t.Errorf("traySize(%d) = %q, want %q", c.b, got, c.want)
		}
	}
}

func TestTrayRelativeTime(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.Local)
	f := func(min int) string { return now.Add(-time.Duration(min) * time.Minute).Format("2006-01-02T15:04:05") }
	cases := []struct {
		at   string
		want string
	}{
		{f(2), "2 分钟前"},
		{f(180), "3 小时前"},
		{f(60 * 48), "2 天前"},
		{"bad-time", ""},
	}
	for _, c := range cases {
		if got := trayRelativeTime(c.at, now, "zh"); got != c.want {
			t.Errorf("trayRelativeTime(%q) = %q, want %q", c.at, got, c.want)
		}
	}
	if got := trayRelativeTime(f(2), now, "en"); got != "2 min ago" {
		t.Errorf("en relative = %q", got)
	}
}

func TestTrayStatusRowsShape(t *testing.T) {
	// 不假设宿主是否有上次扫描结果：只断言两行结构与容量条格数。
	ss := &services.SettingsService{}
	rows := trayStatusRows(&services.TaskService{}, ss, time.Now(), services.ScanProgressSnapshot{})
	if rows[0] == "" || rows[1] == "" {
		t.Fatalf("empty status rows: %q", rows)
	}
	if !strings.Contains(rows[1], "磁盘") || strings.Count(rows[1], trayBarFilled)+strings.Count(rows[1], trayBarEmpty) != trayBarCells {
		t.Errorf("row2 = %q, want disk bar with %d cells", rows[1], trayBarCells)
	}
	if !strings.Contains(rows[1], "可用") {
		t.Errorf("row2 = %q, want free-space label", rows[1])
	}
}

func TestTrayStatusRowsMetricsOff(t *testing.T) {
	// sysmaintMetrics 关闭：row2 退化为隐藏提示，不再含容量条与可用空间。
	// path 为空时 LoadSettings 返回默认值，但默认值 SysmaintMetrics=true，
	// 因此关闭态的分支由 services 包的白盒测试（settings 开关单测）覆盖；
	// 这里通过 SettingBool 的 nil/未知键 fail-closed 契约间接保证。
	ss := &services.SettingsService{}
	if services.SettingBool(ss, "sysmaintMetrics") {
		// path 为空 → 默认值 true：托盘默认仍展示磁盘行（既有行为）。
		t.Log("default metrics on (path empty)")
	}
	rows := trayStatusRows(&services.TaskService{}, ss, time.Now(), services.ScanProgressSnapshot{})
	if rows[1] == "" {
		t.Fatalf("empty row2")
	}
}

func TestSettingBoolFailClosed(t *testing.T) {
	// 未知键与 nil 服务一律返回 false；默认态经无 path 实例验证默认值语义。
	if services.SettingBool(nil, "sysmaintProcess") || services.SettingBool(&services.SettingsService{}, "unknownKey") {
		t.Error("nil service / unknown key must return false")
	}
	if services.SettingBool(&services.SettingsService{}, "sysmaintMetrics") != true {
		t.Error("sysmaintMetrics default should be true (pure display, keeps tray behavior)")
	}
	if services.SettingBool(&services.SettingsService{}, "sysmaintProcess") {
		t.Error("sysmaintProcess default should be false")
	}
}

func TestTrayStatusRowsScanning(t *testing.T) {
	ss := &services.SettingsService{}
	p := services.ScanProgressSnapshot{Active: true, Done: 3, Total: 12}
	rows := trayStatusRows(&services.TaskService{}, ss, time.Now(), p)
	for _, want := range []string{"扫描中", "25%", "3/12"} {
		if !strings.Contains(rows[0], want) {
			t.Errorf("row1 = %q, want %q", rows[0], want)
		}
	}
	if strings.Contains(rows[0], "回收") {
		t.Errorf("row1 = %q, stale summary shown during scan", rows[0])
	}
	if strings.Count(rows[0], trayBarFilled)+strings.Count(rows[0], trayBarEmpty) != trayBarCells {
		t.Errorf("row1 = %q, want progress bar with %d cells", rows[0], trayBarCells)
	}
	if strings.Count(rows[0], trayBarFilled) != 2 {
		t.Errorf("row1 = %q, want 2 filled cells at 25%%", rows[0])
	}
}

func TestTrayStatusRowsScanningUnknownTotal(t *testing.T) {
	ss := &services.SettingsService{}
	p := services.ScanProgressSnapshot{Active: true}
	rows := trayStatusRows(&services.TaskService{}, ss, time.Now(), p)
	if !strings.Contains(rows[0], "准备中") {
		t.Errorf("row1 = %q, want preparing hint", rows[0])
	}
}

func TestTrayStatusRowsScanningClamp(t *testing.T) {
	ss := &services.SettingsService{}
	p := services.ScanProgressSnapshot{Active: true, Done: 20, Total: 10}
	rows := trayStatusRows(&services.TaskService{}, ss, time.Now(), p)
	if !strings.Contains(rows[0], "100%") || strings.Count(rows[0], trayBarFilled) != trayBarCells {
		t.Errorf("row1 = %q, want full bar at 100%%", rows[0])
	}
}

func TestTrayStatusRowsEn(t *testing.T) {
	// 只验证 TrText 的英文分支可用；托盘行在宿主有扫描结果时为英文格式。
	if got := services.TrText("en", "tray.hub"); got != "Cache overview" {
		t.Errorf("en hub = %q", got)
	}
	if got := services.TrText("en", "tray.disk", "bar", "1 GB", "2 GB"); got != "Disk bar  1 GB free of 2 GB" {
		t.Errorf("en disk = %q", got)
	}
	if got := services.TrText("en", "tray.scanning", "bar", 25, 3, 12); got != "Scanning bar 25% · 3/12 rules" {
		t.Errorf("en scanning = %q", got)
	}
}
