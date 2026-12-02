//go:build darwin

package privacy

import (
	"path/filepath"

	"github.com/HanoCode/CachePal/internal/core/rule"
)

// platformCatalog 是 macOS 上可定位、可解释的隐私对象白名单。
// 只列目录级对象，不读单个 Cookie/密码/token 文件；浏览器 profile 通配通过
// 目录存在性探测，不展开到凭据文件。
func platformCatalog(home string) []CatalogItem {
	appSupport := filepath.Join(home, "Library", "Application Support")
	caches := filepath.Join(home, "Library", "Caches")
	return []CatalogItem{
		{ID: "chrome-cache", App: "Chrome", Category: CategoryCache,
			Path: filepath.Join(caches, "Google", "Chrome"), Risk: rule.RiskSafe,
			Consequence: "浏览器缓存，下次访问自动重建"},
		{ID: "chrome-history", App: "Chrome", Category: CategoryHistory,
			Path: filepath.Join(appSupport, "Google", "Chrome", "Default", "History"), Risk: rule.RiskConfirm,
			Consequence: "浏览历史记录，清理后浏览器历史不再显示"},
		{ID: "chrome-cookies", App: "Chrome", Category: CategoryCookies,
			Path: filepath.Join(appSupport, "Google", "Chrome", "Default", "Cookies"), Risk: rule.RiskConfirm,
			Consequence: "登录态 Cookie，清理后可能退出已登录站点", Second: true},
		{ID: "chrome-site-data", App: "Chrome", Category: CategorySiteData,
			Path: filepath.Join(appSupport, "Google", "Chrome", "Default", "Local Storage"), Risk: rule.RiskConfirm,
			Consequence: "站点本地存储，清理后站点偏好与登录态可能重置", Second: true},
		{ID: "edge-cache", App: "Edge", Category: CategoryCache,
			Path: filepath.Join(caches, "Microsoft Edge"), Risk: rule.RiskSafe,
			Consequence: "浏览器缓存，下次访问自动重建"},
		{ID: "safari-cache", App: "Safari", Category: CategoryCache,
			Path: filepath.Join(caches, "com.apple.Safari"), Risk: rule.RiskSafe,
			Consequence: "Safari 缓存，下次访问自动重建"},
		{ID: "safari-history", App: "Safari", Category: CategoryHistory,
			Path: filepath.Join(home, "Library", "Safari", "History.db"), Risk: rule.RiskConfirm,
			Consequence: "Safari 浏览历史，清理后历史记录不再显示"},
		{ID: "firefox-cache", App: "Firefox", Category: CategoryCache,
			Path: filepath.Join(caches, "Firefox"), Risk: rule.RiskSafe,
			Consequence: "Firefox 缓存，下次访问自动重建"},
		{ID: "recent-documents", App: "macOS", Category: CategoryRecentFiles,
			Path: filepath.Join(home, "Library", "Application Support", "com.apple.sharedfilelist"), Risk: rule.RiskConfirm,
			Consequence: "最近打开文档/应用列表，清理后不再显示历史入口"},
		{ID: "clipboard", App: "macOS", Category: CategoryClipboard,
			Path: "", Risk: rule.RiskProtected,
			Consequence: "剪贴板内容可能包含凭据；CachePal 不读取、不缓存、不清空"},
	}
}
