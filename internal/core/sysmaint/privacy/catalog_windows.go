//go:build windows

package privacy

import (
	"path/filepath"

	"github.com/HanoCode/CachePal/internal/core/rule"
)

// platformCatalog 是 Windows 上可定位、可解释的隐私对象白名单。
func platformCatalog(home string) []CatalogItem {
	local := filepath.Join(home, "AppData", "Local")
	roaming := filepath.Join(home, "AppData", "Roaming")
	return []CatalogItem{
		{ID: "chrome-cache", App: "Chrome", Category: CategoryCache,
			Path: filepath.Join(local, "Google", "Chrome", "User Data", "Cache"), Risk: rule.RiskSafe,
			Consequence: "浏览器缓存，下次访问自动重建"},
		{ID: "chrome-history", App: "Chrome", Category: CategoryHistory,
			Path: filepath.Join(local, "Google", "Chrome", "User Data", "Default", "History"), Risk: rule.RiskConfirm,
			Consequence: "浏览历史记录，清理后浏览器历史不再显示"},
		{ID: "chrome-cookies", App: "Chrome", Category: CategoryCookies,
			Path: filepath.Join(local, "Google", "Chrome", "User Data", "Default", "Network", "Cookies"), Risk: rule.RiskConfirm,
			Consequence: "登录态 Cookie，清理后可能退出已登录站点", Second: true},
		{ID: "chrome-site-data", App: "Chrome", Category: CategorySiteData,
			Path: filepath.Join(local, "Google", "Chrome", "User Data", "Default", "Local Storage"), Risk: rule.RiskConfirm,
			Consequence: "站点本地存储，清理后站点偏好与登录态可能重置", Second: true},
		{ID: "edge-cache", App: "Edge", Category: CategoryCache,
			Path: filepath.Join(local, "Microsoft", "Edge", "User Data", "Cache"), Risk: rule.RiskSafe,
			Consequence: "浏览器缓存，下次访问自动重建"},
		{ID: "edge-history", App: "Edge", Category: CategoryHistory,
			Path: filepath.Join(local, "Microsoft", "Edge", "User Data", "Default", "History"), Risk: rule.RiskConfirm,
			Consequence: "浏览历史记录，清理后浏览器历史不再显示"},
		{ID: "firefox-cache", App: "Firefox", Category: CategoryCache,
			Path: filepath.Join(local, "Mozilla", "Firefox", "Profiles", "cache2"), Risk: rule.RiskSafe,
			Consequence: "Firefox 缓存，下次访问自动重建"},
		{ID: "recent-documents", App: "Windows", Category: CategoryRecentFiles,
			Path: filepath.Join(roaming, "Microsoft", "Windows", "Recent"), Risk: rule.RiskConfirm,
			Consequence: "最近打开文档列表，清理后不再显示历史入口"},
		{ID: "clipboard", App: "Windows", Category: CategoryClipboard,
			Path: "", Risk: rule.RiskProtected,
			Consequence: "剪贴板内容可能包含凭据；CachePal 不读取、不缓存、不清空"},
	}
}
