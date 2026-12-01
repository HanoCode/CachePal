//go:build !darwin

package uninstall

// 非 macOS 平台：应用卸载暂不提供（Windows 二期走 MSI 注册表卸载入口，
// 见 docs/sysmaint-design.md §3.4）。

// InstalledApps 返回空清单。
func InstalledApps() ([]App, error) { return []App{}, nil }

// FindLeftovers 返回空。
func FindLeftovers(app App) []Leftover { return nil }

// Protected 恒真（无清单即无可卸载项，安全侧默认拒绝）。
func Protected(bundleID string) bool { return true }

// RunningBundleIDs 返回空集。
func RunningBundleIDs() map[string]bool { return map[string]bool{} }

// StatSize 返回 0。
func StatSize(path string) int64 { return 0 }

// SiblingInstallExists 恒假。
func SiblingInstallExists(bundleID, excluding string) bool { return false }

// MarkIgnoredOrphan 在非 macOS 平台为 no-op。
func MarkIgnoredOrphan(bundleID string) bool { return false }
