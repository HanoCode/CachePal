//go:build !darwin && !windows

package privacy

import (
	"path/filepath"

	"github.com/HanoCode/CachePal/internal/core/rule"
)

// platformCatalog 是 Linux 及其他平台上可定位的隐私对象白名单。
func platformCatalog(home string) []CatalogItem {
	return []CatalogItem{
		{ID: "chrome-cache", App: "Chrome", Category: CategoryCache,
			Path: filepath.Join(home, ".cache", "google-chrome"), Risk: rule.RiskSafe,
			Consequence: "浏览器缓存，下次访问自动重建"},
		{ID: "chrome-history", App: "Chrome", Category: CategoryHistory,
			Path: filepath.Join(home, ".config", "google-chrome", "Default", "History"), Risk: rule.RiskConfirm,
			Consequence: "浏览历史记录，清理后浏览器历史不再显示"},
		{ID: "chrome-cookies", App: "Chrome", Category: CategoryCookies,
			Path: filepath.Join(home, ".config", "google-chrome", "Default", "Cookies"), Risk: rule.RiskConfirm,
			Consequence: "登录态 Cookie，清理后可能退出已登录站点", Second: true},
		{ID: "firefox-cache", App: "Firefox", Category: CategoryCache,
			Path: filepath.Join(home, ".cache", "mozilla"), Risk: rule.RiskSafe,
			Consequence: "Firefox 缓存，下次访问自动重建"},
		{ID: "recent-documents", App: "Desktop", Category: CategoryRecentFiles,
			Path: filepath.Join(home, ".local", "share", "recently-used.xbel"), Risk: rule.RiskConfirm,
			Consequence: "最近打开文档列表，清理后不再显示历史入口"},
		{ID: "clipboard", App: "Desktop", Category: CategoryClipboard,
			Path: "", Risk: rule.RiskProtected,
			Consequence: "剪贴板内容可能包含凭据；CachePal 不读取、不缓存、不清空"},
	}
}
