//go:build linux

package uninstall

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/HanoCode/CachePal/internal/core/executil"
)

// linuxAppImageRoots 只覆盖用户明确用于应用的常见目录，不遍历整个 home。
var linuxAppImageRoots = []string{"Applications", "AppImages"}

func PlatformName() string { return "linux" }

func OfficialUninstallArgv(app App) ([]string, bool, string) {
	if app.UninstallMode != "guide_only" {
		return nil, false, "应用不属于官方引导卸载模式"
	}
	if strings.HasPrefix(app.InstallSource, "Flatpak") && strings.Contains(app.BundleID, ".") {
		return []string{"flatpak", "uninstall", app.BundleID}, true, ""
	}
	if app.InstallSource == "Snap" && strings.HasPrefix(app.BundleID, "snap:") {
		return []string{"snap", "remove", strings.TrimPrefix(app.BundleID, "snap:")}, true, ""
	}
	return nil, false, "AppImage 需要用户在文件管理器或软件中心中确认处理，CachePal 不代删文件"
}

// InstalledAppsWithReport 只读枚举 Flatpak、Snap 和用户常见 AppImage 目录。
// 所有条目均为 guide_only，CachePal 不执行包管理器卸载命令。
func InstalledAppsWithReport() ([]App, ScanReport, error) {
	home, _ := os.UserHomeDir()
	report := ScanReport{Roots: []string{"flatpak --user", "flatpak --system", "snap"}}
	apps := make([]App, 0)
	apps = append(apps, scanFlatpak(&report)...)
	apps = append(apps, scanSnap(&report)...)
	if home != "" {
		for _, relative := range linuxAppImageRoots {
			root := filepath.Join(home, relative)
			report.Roots = append(report.Roots, root)
			apps = append(apps, scanAppImages(root, &report)...)
		}
	}
	sort.SliceStable(apps, func(i, j int) bool { return strings.ToLower(apps[i].Name) < strings.ToLower(apps[j].Name) })
	if report.VisitedRoots == 0 && len(report.Errors) > 0 {
		return apps, report, fmt.Errorf("unable to read Linux application sources")
	}
	return apps, report, nil
}

func InstalledApps() ([]App, error) {
	apps, _, err := InstalledAppsWithReport()
	return apps, err
}

func scanFlatpak(report *ScanReport) []App {
	// 固定系统目录查找：不读 PATH。
	if _, err := executil.Lookup("flatpak"); err != nil {
		report.Errors = append(report.Errors, "flatpak: command not found")
		return nil
	}
	out, err := executil.Run(context.Background(), 20*time.Second, "flatpak", "list", "--app", "--columns=application,name,version,installation")
	if err != nil {
		report.Errors = append(report.Errors, "flatpak: "+err.Error())
		return nil
	}
	report.VisitedRoots++
	var apps []App
	seen := make(map[string]bool)
	scanner := bufio.NewScanner(strings.NewReader(string(out)))
	for scanner.Scan() {
		fields := splitCommandFields(scanner.Text())
		if len(fields) < 2 || fields[0] == "Application" {
			continue
		}
		name := fields[1]
		version := ""
		installation := "Flatpak"
		if len(fields) > 2 {
			version = fields[2]
		}
		if len(fields) > 3 && fields[3] != "" {
			installation = "Flatpak (" + fields[3] + ")"
		}
		if seen[fields[0]] {
			continue
		}
		seen[fields[0]] = true
		apps = append(apps, guideApp(name, fields[0], version, installation, []string{"打开软件中心或运行 Flatpak 管理器", "使用系统提供的卸载按钮"}))
		report.Discovered++
	}
	return apps
}

func scanSnap(report *ScanReport) []App {
	if _, err := executil.Lookup("snap"); err != nil {
		report.Errors = append(report.Errors, "snap: command not found")
		return nil
	}
	out, err := executil.Run(context.Background(), 20*time.Second, "snap", "list")
	if err != nil {
		report.Errors = append(report.Errors, "snap: "+err.Error())
		return nil
	}
	report.VisitedRoots++
	var apps []App
	seen := make(map[string]bool)
	scanner := bufio.NewScanner(strings.NewReader(string(out)))
	for scanner.Scan() {
		fields := splitCommandFields(scanner.Text())
		if len(fields) < 2 || fields[0] == "Name" {
			continue
		}
		if seen[fields[0]] {
			continue
		}
		seen[fields[0]] = true
		apps = append(apps, guideApp(fields[0], "snap:"+fields[0], fields[1], "Snap", []string{"打开软件中心或 Snap 管理器", "使用系统提供的卸载按钮"}))
		report.Discovered++
	}
	return apps
}

// splitCommandFields 优先使用命令的制表符分隔格式，兼容名称包含空格的条目。
func splitCommandFields(line string) []string {
	if strings.Contains(line, "\t") {
		parts := strings.Split(line, "\t")
		for i := range parts {
			parts[i] = strings.TrimSpace(parts[i])
		}
		return parts
	}
	return strings.Fields(line)
}

func scanAppImages(root string, report *ScanReport) []App {
	entries, err := os.ReadDir(root)
	if err != nil {
		if !os.IsNotExist(err) {
			report.Errors = append(report.Errors, root+": "+err.Error())
		}
		return nil
	}
	report.VisitedRoots++
	var apps []App
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".appimage") {
			continue
		}
		path := filepath.Join(root, entry.Name())
		name := strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name()))
		apps = append(apps, guideApp(name, path, "", "AppImage", []string{"该 AppImage 是独立文件", "删除文件前请先确认不再需要；CachePal 不直接删除"}))
		report.Discovered++
	}
	return apps
}

func guideApp(name, id, version, source string, guide []string) App {
	return App{Name: name, Path: id, BundleID: id, Version: version, InstallSource: source, InstallLocation: id, UninstallGuide: guide, UninstallMode: "guide_only", CanUninstall: false, RunningKnown: false}
}

func FindLeftovers(app App) []Leftover { return nil }
func FindLeftoversWithIndex(app App, index map[string][]string) []Leftover {
	home, _ := os.UserHomeDir()
	if home == "" || app.BundleID == "" {
		return nil
	}
	var candidates []struct{ path, location string }
	switch {
	case strings.HasPrefix(app.InstallSource, "Flatpak"):
		for _, base := range []string{".var/app/" + app.BundleID, ".config/" + app.BundleID, ".cache/" + app.BundleID} {
			candidates = append(candidates, struct{ path, location string }{filepath.Join(home, base), "Linux 用户数据"})
		}
	case app.InstallSource == "Snap":
		name := strings.TrimPrefix(app.BundleID, "snap:")
		for _, base := range []string{"snap/" + name, ".config/" + name, ".cache/" + name} {
			candidates = append(candidates, struct{ path, location string }{filepath.Join(home, base), "Linux 用户数据"})
		}
	}
	var found []Leftover
	for _, candidate := range candidates {
		if _, err := os.Lstat(candidate.path); err == nil {
			found = append(found, Leftover{Path: candidate.path, Location: candidate.location, Kind: "bundle", Confidence: "medium", Reason: "根据 Flatpak/Snap 应用 ID 精确匹配用户数据目录"})
		}
	}
	sort.Slice(found, func(i, j int) bool { return found[i].Path < found[j].Path })
	return found
}
func Protected(bundleID string) bool                       { return true }
func RunningBundleIDs() map[string]bool                    { return map[string]bool{} }
func RunningBundleIDsKnown() bool                          { return false }
func StatSize(path string) int64                           { return 0 }
func SiblingInstallExists(bundleID, excluding string) bool { return false }
func MarkIgnoredOrphan(bundleID string) bool               { return false }

func IsIgnoredOrphan(bundleID string) bool { return false }
