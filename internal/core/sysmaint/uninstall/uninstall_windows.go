//go:build windows

package uninstall

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/sys/windows/registry"
)

func findWindowsLeftovers(app App) []Leftover {
	if app.BundleID == "" {
		return nil
	}
	base := os.Getenv("APPDATA")
	local := os.Getenv("LOCALAPPDATA")
	if base == "" && local == "" {
		return nil
	}
	parts := []string{app.Name, app.BundleID}
	seen := make(map[string]bool)
	var found []Leftover
	for _, root := range []struct{ path, label string }{{base, "Roaming 应用数据"}, {local, "Local 应用数据"}} {
		if root.path == "" {
			continue
		}
		for _, part := range parts {
			candidate := filepath.Join(root.path, part)
			if seen[candidate] {
				continue
			}
			if _, err := os.Lstat(candidate); err == nil {
				seen[candidate] = true
				found = append(found, Leftover{Path: candidate, Location: root.label, Kind: "name", Confidence: "medium", Reason: "根据应用名称或注册表标识匹配用户数据目录"})
			}
		}
	}
	sort.Slice(found, func(i, j int) bool { return found[i].Path < found[j].Path })
	return found
}

var windowsUninstallRoots = []struct {
	root   registry.Key
	path   string
	access uint32
	name   string
}{
	{registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Uninstall`, registry.READ, "Windows 用户卸载清单"},
	{registry.LOCAL_MACHINE, `Software\Microsoft\Windows\CurrentVersion\Uninstall`, registry.READ | registry.WOW64_64KEY, "Windows 系统卸载清单"},
	{registry.LOCAL_MACHINE, `Software\Microsoft\Windows\CurrentVersion\Uninstall`, registry.READ | registry.WOW64_32KEY, "Windows 32 位卸载清单"},
}

func PlatformName() string { return "windows" }

func OfficialUninstallArgv(app App) ([]string, bool, string) {
	return nil, false, "Windows 卸载必须由系统应用设置或厂商卸载程序发起，CachePal 不执行注册表命令"
}

// InstalledAppsWithReport 只读枚举 Windows 官方卸载注册表，不执行卸载命令。
func InstalledAppsWithReport() ([]App, ScanReport, error) {
	report := ScanReport{}
	apps := make([]App, 0)
	seen := make(map[string]bool)
	for _, source := range windowsUninstallRoots {
		report.Roots = append(report.Roots, source.name)
		key, err := registry.OpenKey(source.root, source.path, source.access)
		if err != nil {
			report.Errors = append(report.Errors, source.name+": "+err.Error())
			continue
		}
		report.VisitedRoots++
		names, err := key.ReadSubKeyNames(-1)
		_ = key.Close()
		if err != nil {
			report.Errors = append(report.Errors, source.name+": "+err.Error())
			continue
		}
		for _, name := range names {
			app, ok := readWindowsApp(source.root, source.path, name, source.access)
			if !ok || strings.TrimSpace(app.Name) == "" {
				continue
			}
			keyID := strings.ToLower(app.Name + "\x00" + app.Version + "\x00" + app.InstallLocation)
			if seen[keyID] {
				continue
			}
			seen[keyID] = true
			report.Discovered++
			apps = append(apps, app)
		}
	}
	sort.SliceStable(apps, func(i, j int) bool { return strings.ToLower(apps[i].Name) < strings.ToLower(apps[j].Name) })
	if report.VisitedRoots == 0 {
		return apps, report, fmt.Errorf("unable to read any Windows uninstall registry root")
	}
	return apps, report, nil
}

func InstalledApps() ([]App, error) {
	apps, _, err := InstalledAppsWithReport()
	return apps, err
}

func readWindowsApp(root registry.Key, base, name string, access uint32) (App, bool) {
	key, err := registry.OpenKey(root, base+`\`+name, access)
	if err != nil {
		return App{}, false
	}
	defer key.Close()
	get := func(field string) string {
		value, _, err := key.GetStringValue(field)
		if err != nil {
			return ""
		}
		return strings.TrimSpace(value)
	}
	displayName := get("DisplayName")
	if displayName == "" {
		return App{}, false
	}
	installLocation := get("InstallLocation")
	app := App{
		Name:            displayName,
		Path:            installLocation,
		BundleID:        get("PSChildName"),
		Version:         get("DisplayVersion"),
		Publisher:       get("Publisher"),
		InstallSource:   "Windows 注册表卸载清单",
		InstallLocation: installLocation,
		UninstallGuide:  []string{"打开 Windows 设置 → 应用 → 已安装的应用", "在应用列表中找到该应用后，使用系统提供的卸载按钮"},
		UninstallMode:   "guide_only",
		CanUninstall:    false,
		RunningKnown:    false,
	}
	if app.BundleID == "" {
		app.BundleID = name
	}
	return app, true
}

func FindLeftovers(app App) []Leftover { return findWindowsLeftovers(app) }
func FindLeftoversWithIndex(app App, index map[string][]string) []Leftover {
	return findWindowsLeftovers(app)
}
func Protected(bundleID string) bool                       { return true }
func RunningBundleIDs() map[string]bool                    { return map[string]bool{} }
func RunningBundleIDsKnown() bool                          { return false }
func StatSize(path string) int64                           { return 0 }
func SiblingInstallExists(bundleID, excluding string) bool { return false }
func MarkIgnoredOrphan(bundleID string) bool               { return false }

func IsIgnoredOrphan(bundleID string) bool                          { return false }
