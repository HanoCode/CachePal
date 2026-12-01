//go:build darwin

package uninstall

import (
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// scanRoots 是应用清单扫描根。
var scanRoots = []string{"/Applications", "Applications"} // 第二项相对 home

// RunningBundleIDs 返回正在运行应用的 bundle ID 集合（小写）。
// 经 osascript 查前端应用；后台进程由进程页管理，这里只挡「看得见在跑」的应用。
func RunningBundleIDs() map[string]bool {
	out, err := exec.Command("osascript", "-e",
		`tell application "System Events" to get bundle identifier of every application process`).Output()
	set := make(map[string]bool)
	if err != nil {
		return set // 查询失败返回空集：卸载时 unknown 状态不额外阻断（Trash 层有 safety 兜底）
	}
	for _, id := range strings.Split(strings.TrimSpace(string(out)), ", ") {
		if id = strings.TrimSpace(id); id != "" {
			set[strings.ToLower(id)] = true
		}
	}
	return set
}

// InstalledApps 返回已安装应用清单（含运行标记；大小惰性统计不在本函数）。
func InstalledApps() ([]App, error) {
	home, _ := os.UserHomeDir()
	running := RunningBundleIDs()
	var apps []App
	seen := make(map[string]bool)
	for _, root := range scanRoots {
		dir := root
		if !filepath.IsAbs(dir) && home != "" {
			dir = filepath.Join(home, root)
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() || !strings.HasSuffix(e.Name(), ".app") {
				continue
			}
			path := filepath.Join(dir, e.Name())
			app := readAppBundle(path)
			if app.BundleID == "" || seen[app.Path] {
				continue
			}
			seen[app.Path] = true
			app.Running = running[strings.ToLower(app.BundleID)]
			apps = append(apps, app)
		}
	}
	sort.Slice(apps, func(i, j int) bool { return apps[i].Name < apps[j].Name })
	return apps, nil
}

// readAppBundle 读 Info.plist 提取名称/bundle ID/版本。Info.plist 是二进制或
// XML 两种格式；这里读 CFBundleIdentifier 用 plutil 转成 XML 后提取（系统自带，
// 一次子进程比手写二进制 plist 解析可靠）。
func readAppBundle(path string) App {
	app := App{Name: strings.TrimSuffix(filepath.Base(path), ".app"), Path: path}
	out, err := exec.Command("plutil", "-convert", "xml1", "-o", "-",
		filepath.Join(path, "Contents", "Info.plist")).Output()
	if err != nil {
		return app
	}
	xml := string(out)
	app.BundleID = extractPlistString(xml, "CFBundleIdentifier")
	app.Version = extractPlistString(xml, "CFBundleShortVersionString")
	return app
}

// extractPlistString 提取 <key>K</key> 后的 <string> 值（与 startup 包同一手法）。
func extractPlistString(xml, key string) string {
	marker := "<key>" + key + "</key>"
	i := strings.Index(xml, marker)
	if i < 0 {
		return ""
	}
	rest := xml[i+len(marker):]
	s := strings.Index(rest, "<string>")
	if s < 0 {
		return ""
	}
	rest = rest[s+len("<string>"):]
	e := strings.Index(rest, "</string>")
	if e < 0 {
		return ""
	}
	return strings.TrimSpace(rest[:e])
}

// Protected 判断 bundle ID 是否在保护名单（前缀匹配，dsh 同款语义）。
func Protected(bundleID string) bool {
	lower := strings.ToLower(strings.TrimSpace(bundleID))
	if lower == "" {
		return true // 无 bundle ID 的应用不提供卸载
	}
	for _, p := range protectedPrefixes {
		if strings.HasPrefix(lower, strings.ToLower(p)) {
			return true
		}
	}
	return false
}

// orphanPersistentStore 是忽略残留的本地持久化存储路径。
// 用于跨扫描/会话保持用户“始终忽略”标记。
var orphanPersistentStore = func() string {
	home, _ := os.UserHomeDir()
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".cachepal", "ignored_orphans.txt")
}()

// ignoredOrphans 读取持久化的被忽略 bundle ID 集合。
func ignoredOrphans() map[string]bool {
	result := make(map[string]bool)
	data, err := os.ReadFile(orphanPersistentStore)
	if err != nil {
		return result
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			result[strings.ToLower(line)] = true
		}
	}
	return result
}

// isIgnoredOrphan 判断 bundle ID 是否在用户“始终忽略”列表中。
func isIgnoredOrphan(bundleID string) bool {
	lower := strings.ToLower(strings.TrimSpace(bundleID))
	if lower == "" {
		return false
	}
	return ignoredOrphans()[lower]
}

// MarkIgnoredOrphan 将 bundle ID 添加到用户“始终忽略”列表并持久化。
// 导出函数，供 services 层调用。对应 PureMac ignoredOrphansKey 模式。
func MarkIgnoredOrphan(bundleID string) bool {
	markIgnoredOrphan(bundleID)
	return true
}

// markIgnoredOrphan 将 bundle ID 添加到用户“始终忽略”列表并持久化。
// 对应 PureMac ignoredOrphansKey 模式，让用户可标记误判的残留。
func markIgnoredOrphan(bundleID string) {
	lower := strings.ToLower(strings.TrimSpace(bundleID))
	if lower == "" {
		return
	}
	ignored := ignoredOrphans()
	if !ignored[lower] {
		ignored[lower] = true
		var lines []string
		for k := range ignored {
			lines = append(lines, k)
		}
		os.MkdirAll(filepath.Dir(orphanPersistentStore), 0755)
		os.WriteFile(orphanPersistentStore, []byte(strings.Join(lines, "\n")+"\n"), 0644)
	}
}

// contains 检查字符串切片是否包含目标字符串（忽略大小写）。
func contains(arr []string, target string) bool {
	for _, a := range arr {
		if strings.ToLower(strings.TrimSpace(a)) == target {
			return true
		}
	}
	return false
}

// NameVariants 生成保守名称变体：原名 + 去空格，仅当名称 ≥5 字符且非通用词。
func NameVariants(name string) []string {
	trimmed := strings.TrimSpace(name)
	lower := strings.ToLower(trimmed)
	if len([]rune(trimmed)) < 5 || genericNameWords[lower] {
		return nil
	}
	seen := map[string]bool{trimmed: true}
	out := []string{trimmed}
	if noSpace := strings.ReplaceAll(trimmed, " ", ""); !seen[noSpace] {
		seen[noSpace] = true
		out = append(out, noSpace)
	}
	return out
}

// FindLeftovers 发现一个应用的相关残留。hasSibling 时共享数据全部跳过
// （兄弟安装位守卫：同 bundle ID 在别处仍安装，只移除 .app 本体）。
func FindLeftovers(app App) []Leftover {
	home, _ := os.UserHomeDir()
	if home == "" {
		return nil
	}
	bundleID := app.BundleID
	variants := NameVariants(app.Name)
	hasSibling := SiblingInstallExists(bundleID, app.Path)

	// 如果 bundle ID 在用户忽略列表中，直接返回空
	if isIgnoredOrphan(bundleID) {
		return nil
	}

	var found []Leftover
	seen := make(map[string]bool)
	add := func(path, location, kind string) {
		if seen[path] {
			return
		}
		seen[path] = true
		found = append(found, Leftover{Path: path, Location: location, Kind: kind})
	}

	// 11 类固定位置 + bundle ID / 名称变体。
	candidates := make([]struct{ Loc, Child, Kind string }, 0, len(genericLocations)+len(variants)*len(variantLocations))
	for _, loc := range genericLocations {
		candidates = append(candidates, struct{ Loc, Child, Kind string }{loc.Dir, bundleID + loc.Suffix, "bundle"})
	}
	for _, v := range variants {
		for _, dir := range variantLocations {
			candidates = append(candidates, struct{ Loc, Child, Kind string }{dir, v, "name"})
		}
	}
	for _, c := range candidates {
		if hasSibling && c.Kind == "bundle" {
			continue
		}
		path := filepath.Join(home, filepath.FromSlash(c.Loc), c.Child)
		if fileExists(path) {
			add(path, c.Loc, c.Kind)
		}
	}

	// Group Containers：bundle ID 后缀或包含匹配（dsh 同款）；兄弟守卫同样豁免。
	if !hasSibling {
		groupDir := filepath.Join(home, "Library", "Group Containers")
		if entries, err := os.ReadDir(groupDir); err == nil {
			for _, e := range entries {
				name := e.Name()
				if strings.HasSuffix(name, bundleID) || strings.Contains(name, bundleID) {
					groupPath := filepath.Join(groupDir, name)
					add(groupPath, "Library/Group Containers", "group")
				}
			}
		}
	}

	sort.Slice(found, func(i, j int) bool { return found[i].Path < found[j].Path })
	return found
}

// SiblingInstallExists 判断同 bundle ID 是否在别的安装位仍存在。
func SiblingInstallExists(bundleID, excluding string) bool {
	home, _ := os.UserHomeDir()
	running := RunningBundleIDs()
	_ = running
	for _, root := range scanRoots {
		dir := root
		if !filepath.IsAbs(dir) && home != "" {
			dir = filepath.Join(home, root)
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() || !strings.HasSuffix(e.Name(), ".app") {
				continue
			}
			path := filepath.Join(dir, e.Name())
			if path == excluding {
				continue
			}
			// 只读 bundle ID，不取版本（兄弟判断要快）。
			out, err := exec.Command("plutil", "-convert", "xml1", "-o", "-",
				filepath.Join(path, "Contents", "Info.plist")).Output()
			if err != nil {
				continue
			}
			if extractPlistString(string(out), "CFBundleIdentifier") == bundleID {
				return true
			}
		}
	}
	return false
}

// StatSize 统计目录/文件总大小（惰性调用，清单页按需取）。
func StatSize(path string) int64 {
	var total int64
	filepath.Walk(path, func(_ string, info os.FileInfo, err error) error {
		if err == nil && info != nil && !info.IsDir() {
			total += info.Size()
		}
		return nil
	})
	return total
}

func fileExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}
