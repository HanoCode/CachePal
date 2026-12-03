package services

import (
	"os/exec"
	"runtime"
	"strconv"
	"strings"

	"github.com/HanoCode/CachePal/internal/core/fda"
)

// FDADTO is the frontend-facing FDA state plus per-category availability.
type FDADTO struct {
	Status     fda.Status     `json:"status"`
	Granted    bool           `json:"granted"`
	Detail     string         `json:"detail"`
	Categories []fda.Category `json:"categories"`
	IsMacOS    bool           `json:"isMacOS"`
}

// fdaCategories are the scan categories that may touch FDA-protected areas.
// "system" covers /Library and Containers; "office" covers Mail/Safari data.
// Other categories (agent/devtool/devenv/browser/social/game/diagnostic/other)
// work without FDA.
var fdaCategories = []struct {
	id       string
	needsFDA bool
}{
	{"agent", false}, {"devtool", false}, {"devenv", false},
	{"browser", false}, {"social", false}, {"game", false},
	{"diagnostic", false}, {"other", false},
	{"system", true}, {"office", true},
}

// FDAStatus performs a real FDA probe and folds protected categories when
// access is denied. Other categories remain available so the app is usable
// with FDA fully refused.
func (s *SettingsService) FDAStatus() FDADTO {
	d := fda.Detect()
	out := FDADTO{
		Status:     d.Status,
		Granted:    d.Granted,
		Detail:     d.Detail,
		Categories: []fda.Category{},
		IsMacOS:    runtime.GOOS == "darwin",
	}
	for _, c := range fdaCategories {
		cat := fda.Category{ID: c.id, NeedsFDA: c.needsFDA, Available: true}
		if c.needsFDA && d.Status == fda.StatusDenied {
			cat.Available = false
			cat.Reason = "需要完全磁盘访问才能扫描此区域"
		}
		out.Categories = append(out.Categories, cat)
	}
	return out
}

// OpenPrivacySettings opens macOS System Settings → Privacy → Full Disk
// Access. No-op (returns a message) on other platforms.
func (s *SettingsService) OpenPrivacySettings() string {
	uri := fullDiskAccessSettingsURI()
	if uri == "" {
		return "仅在 macOS 上可用"
	}
	// Start, not Run: System Settings returns quickly but may exit non-zero.
	// 使用系统绝对路径，避免 PATH 劫持。
	cmd := exec.Command("/usr/bin/open", uri)
	if err := cmd.Start(); err != nil {
		return err.Error()
	}
	go func() { _ = cmd.Wait() }()
	return ""
}

// fullDiskAccessSettingsURI 返回固定、版本匹配的 macOS 完全磁盘访问设置页。
// WebView 不接收任意 URL，只由后端映射到已知系统设置。
func fullDiskAccessSettingsURI() string {
	if runtime.GOOS != "darwin" {
		return ""
	}
	// macOS 13 起安全与隐私偏好面板改为 Privacy & Security 设置扩展；
	// Monterey 及更早版本仍需要旧 preference pane 才能落到同一页。
	if major := macosMajorVersion(); major > 0 && major < 13 {
		return "x-apple.systempreferences:com.apple.preference.security?Privacy_AllFiles"
	}
	return "x-apple.systempreferences:com.apple.settings.PrivacySecurity.extension?Privacy_AllFiles"
}

func macosMajorVersion() int {
	out, err := exec.Command("sw_vers", "-productVersion").Output()
	if err != nil {
		return 0
	}
	major := strings.Split(strings.TrimSpace(string(out)), ".")[0]
	n, err := strconv.Atoi(major)
	if err != nil {
		return 0
	}
	return n
}
