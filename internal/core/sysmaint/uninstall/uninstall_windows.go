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

// OfficialUninstallArgv 从注册表命令构造受控卸载 argv。
// 前端只能传扫描得到的 appPath，命令本身来自后端重新读取的注册表，
// 且只接受绝对路径下的可信卸载器，不接受 cmd/powershell 等任意宿主。
func OfficialUninstallArgv(app App) ([]string, bool, string) {
	raw := strings.TrimSpace(app.UninstallCommand)
	if raw == "" {
		return nil, false, "该应用未提供卸载命令，请在系统设置中卸载"
	}
	argv, ok := parseWindowsCommand(raw)
	if !ok || len(argv) == 0 {
		return nil, false, "卸载命令格式无法安全解析"
	}
	exe := argv[0]
	base := strings.ToLower(filepath.Base(exe))
	if base == "msiexec.exe" {
		argv = msiUninstallArgv(argv)
		if len(argv) == 0 {
			return nil, false, "MSI 卸载标识缺失或不合法"
		}
		exe = argv[0]
		base = "msiexec.exe"
	}
	if !trustedWindowsUninstaller(exe, base) {
		return nil, false, "卸载器不在可信目录或属于受限宿主，拒绝执行"
	}
	return argv, true, ""
}

// trustedWindowsUninstaller 校验卸载器可执行文件。
// 允许系统目录、Program Files、ProgramData 与用户 AppData 下的绝对路径；
// cmd/powershell 等宿主即使位于系统目录也拒绝，防止任意命令执行。
func trustedWindowsUninstaller(exe, base string) bool {
	switch base {
	case "cmd.exe", "cmd", "powershell.exe", "powershell", "pwsh.exe", "pwsh",
		"reg.exe", "regsvr32.exe", "rundll32.exe", "wscript.exe", "cscript.exe", "mshta.exe":
		return false
	}
	if !filepath.IsAbs(exe) {
		return false
	}
	clean := filepath.Clean(exe)
	lower := strings.ToLower(clean)
	if _, err := os.Stat(clean); err != nil {
		return false
	}
	for _, root := range []string{"program files", "program files (x86)", "programdata", "windows"} {
		if strings.Contains(lower, string(filepath.Separator)+root+string(filepath.Separator)) {
			return true
		}
	}
	if appData := strings.ToLower(os.Getenv("LOCALAPPDATA")); appData != "" && strings.HasPrefix(lower, strings.ToLower(appData)+string(filepath.Separator)) {
		return true
	}
	if appData := strings.ToLower(os.Getenv("APPDATA")); appData != "" && strings.HasPrefix(lower, strings.ToLower(appData)+string(filepath.Separator)) {
		return true
	}
	return false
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
	quiet := get("QuietUninstallString")
	if quiet == "" {
		quiet = get("UninstallString")
	}
	installLocation := get("InstallLocation")
	registryKey := get("PSChildName")
	if registryKey == "" {
		registryKey = name
	}
	app := App{
		Name:            displayName,
		Path:            installLocation,
		BundleID:        registryKey,
		Version:         get("DisplayVersion"),
		Publisher:       get("Publisher"),
		InstallSource:   "Windows 注册表卸载清单",
		InstallLocation: installLocation,
		// RegistryKey 与 winget 的 PackageIdentifier 同为注册表子键名，
		// 用于软件信息库的精确匹配（见 appcatalog.lookupWindows）。
		RegistryKey:      registryKey,
		UninstallGuide:   []string{"打开 Windows 设置 → 应用 → 已安装的应用", "在应用列表中找到该应用后，使用系统提供的卸载按钮"},
		UninstallMode:    "guide_only",
		CanUninstall:     false,
		UninstallCommand: quiet,
		RunningKnown:     false,
	}
	// 简介由软件信息库（winget 数据）按 RegistryKey / DisplayName / Publisher 补齐；
	// Windows 扫描器不读任何应用内描述文件，因此这里直接解析。
	app.Description = ResolveDescription(app)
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

func IsIgnoredOrphan(bundleID string) bool { return false }
