package services

import (
	"os/exec"
	"runtime"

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
	if runtime.GOOS != "darwin" {
		return "仅在 macOS 上可用"
	}
	// Start, not Run: System Settings returns quickly but may exit non-zero.
	cmd := exec.Command("open", "x-apple.systempreferences:com.apple.preference.security?Privacy_AllFiles")
	if err := cmd.Start(); err != nil {
		return err.Error()
	}
	go func() { _ = cmd.Wait() }()
	return ""
}
