//go:build darwin

package uninstall

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// scanRoots 是应用清单扫描根。
var scanRoots = []string{"/Applications", "Applications"} // 第二项相对 home

type bundleMetadataCacheEntry struct {
	Size       int64  `json:"size"`
	ModifiedNS int64  `json:"modifiedNs"`
	Name       string `json:"name"`
	BundleID   string `json:"bundleId"`
	Version    string `json:"version"`
}

var bundleMetadataCache = struct {
	sync.Mutex
	loaded bool
	items  map[string]bundleMetadataCacheEntry
}{}

func bundleMetadataCachePath() string {
	home, _ := os.UserHomeDir()
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".cachepal", "uninstall-journals", "bundle-cache.json")
}

func loadBundleMetadataCache() map[string]bundleMetadataCacheEntry {
	bundleMetadataCache.Lock()
	defer bundleMetadataCache.Unlock()
	if bundleMetadataCache.loaded {
		return bundleMetadataCache.items
	}
	bundleMetadataCache.loaded = true
	bundleMetadataCache.items = make(map[string]bundleMetadataCacheEntry)
	path := bundleMetadataCachePath()
	if path == "" {
		return bundleMetadataCache.items
	}
	raw, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(raw, &bundleMetadataCache.items) != nil {
		bundleMetadataCache.items = make(map[string]bundleMetadataCacheEntry)
	}
	return bundleMetadataCache.items
}

func saveBundleMetadataCache() {
	bundleMetadataCache.Lock()
	defer bundleMetadataCache.Unlock()
	path := bundleMetadataCachePath()
	if path == "" || len(bundleMetadataCache.items) == 0 {
		return
	}
	raw, err := json.Marshal(bundleMetadataCache.items)
	if err != nil || os.MkdirAll(filepath.Dir(path), 0o700) != nil {
		return
	}
	tmp := path + ".tmp"
	if os.WriteFile(tmp, raw, 0o600) == nil {
		_ = os.Rename(tmp, path)
	}
}

// RunningBundleIDs 返回正在运行应用的 bundle ID 集合（小写）。
// 经 osascript 查前端应用；后台进程由进程页管理，这里只挡「看得见在跑」的应用。
func RunningBundleIDs() map[string]bool {
	ids, _ := runningBundleIDs()
	return ids
}

// RunningBundleIDsKnown 报告运行状态查询是否成功。
func RunningBundleIDsKnown() bool {
	_, known := runningBundleIDs()
	return known
}

func PlatformName() string { return "darwin" }

func OfficialUninstallArgv(app App) ([]string, bool, string) {
	return nil, false, "macOS 应用使用 CachePal 回收站卸载流程"
}

// InstalledApps 返回已安装应用清单（含运行标记；大小惰性统计不在本函数）。
func InstalledApps() ([]App, error) {
	apps, _, err := InstalledAppsWithReport()
	return apps, err
}

// InstalledAppsWithReport discovers first-level application bundles and keeps
// enough diagnostics to distinguish an empty machine from an inaccessible root.
func InstalledAppsWithReport() ([]App, ScanReport, error) {
	home, _ := os.UserHomeDir()
	report := ScanReport{Roots: make([]string, 0, len(scanRoots))}
	var apps []App
	seen := make(map[string]bool)
	for _, root := range scanRoots {
		dir := root
		if !filepath.IsAbs(dir) && home != "" {
			dir = filepath.Join(home, root)
		}
		report.Roots = append(report.Roots, dir)
		entries, err := os.ReadDir(dir)
		if err != nil {
			report.Errors = append(report.Errors, dir+": "+err.Error())
			continue
		}
		report.VisitedRoots++
		for _, e := range entries {
			if !e.IsDir() || !strings.HasSuffix(e.Name(), ".app") {
				continue
			}
			path := filepath.Join(dir, e.Name())
			app := readAppBundle(path)
			if seen[app.Path] {
				report.SkippedMetadata++
				continue
			}
			seen[app.Path] = true
			// 运行状态由后台阶段补齐，避免 AppleScript 阻塞首屏清单。
			app.RunningKnown = false
			apps = append(apps, app)
			report.Discovered++
		}
	}
	sort.Slice(apps, func(i, j int) bool { return apps[i].Name < apps[j].Name })
	if report.VisitedRoots == 0 {
		return apps, report, fmt.Errorf("unable to read any application scan root")
	}
	return apps, report, nil
}

var runningCache = struct {
	sync.Mutex
	known bool
	ids   map[string]bool
}{}

func runningBundleIDs() (map[string]bool, bool) {
	runningCache.Lock()
	defer runningCache.Unlock()
	if runningCache.ids != nil {
		return runningCache.ids, runningCache.known
	}
	out, err := exec.Command("osascript", "-e",
		`tell application "System Events" to get bundle identifier of every application process`).Output()
	ids := make(map[string]bool)
	if err == nil {
		for _, id := range strings.Split(strings.TrimSpace(string(out)), ", ") {
			if id = strings.TrimSpace(id); id != "" {
				ids[strings.ToLower(id)] = true
			}
		}
	}
	runningCache.known = err == nil
	runningCache.ids = ids
	return ids, err == nil
}

// readAppBundle 读 Info.plist 提取名称/bundle ID/版本。Info.plist 是二进制或
// XML 两种格式；这里读 CFBundleIdentifier 用 plutil 转成 XML 后提取（系统自带，
// 一次子进程比手写二进制 plist 解析可靠）。
func readAppBundle(path string) App {
	app := App{Name: strings.TrimSuffix(filepath.Base(path), ".app"), Path: path, UninstallMode: "trash_bundle", InstallSource: "macOS application bundle", CanUninstall: true}
	if info, err := os.Stat(path); err == nil {
		app.InstalledAt = info.ModTime().Format("2006-01-02")
		app.LastUsedAt = info.ModTime().Format("2006-01-02")
	}
	app.IconDataURL = readAppIcon(path)
	if info, err := os.Stat(filepath.Join(path, "Contents", "Info.plist")); err == nil {
		cache := loadBundleMetadataCache()
		if cached, ok := cache[path]; ok && cached.Size == info.Size() && cached.ModifiedNS == info.ModTime().UnixNano() {
			app.Name, app.BundleID, app.Version = cached.Name, cached.BundleID, cached.Version
			if app.BundleID == "" {
				app.MetadataError = "Info.plist 缺少 CFBundleIdentifier"
				app.CanUninstall = false
				app.UninstallMode = "unsupported"
			}
			return app
		}
	}
	out, err := exec.Command("plutil", "-convert", "xml1", "-o", "-",
		filepath.Join(path, "Contents", "Info.plist")).Output()
	if err != nil {
		app.MetadataError = "无法读取 Contents/Info.plist"
		app.CanUninstall = false
		app.UninstallMode = "unsupported"
		return app
	}
	xml := string(out)
	app.BundleID = extractPlistString(xml, "CFBundleIdentifier")
	app.Version = extractPlistString(xml, "CFBundleShortVersionString")
	if app.BundleID == "" {
		app.MetadataError = "Info.plist 缺少 CFBundleIdentifier"
		app.CanUninstall = false
		app.UninstallMode = "unsupported"
	}
	if info, statErr := os.Stat(filepath.Join(path, "Contents", "Info.plist")); statErr == nil {
		cache := loadBundleMetadataCache()
		cache[path] = bundleMetadataCacheEntry{Size: info.Size(), ModifiedNS: info.ModTime().UnixNano(), Name: app.Name, BundleID: app.BundleID, Version: app.Version}
		go saveBundleMetadataCache()
	}
	return app
}

// readAppIcon 从应用资源中提取小尺寸 PNG，限制输出大小，避免把大图标塞进清单。
func readAppIcon(appPath string) string {
	resources := filepath.Join(appPath, "Contents", "Resources")
	entries, err := os.ReadDir(resources)
	if err != nil {
		return ""
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".icns") {
			continue
		}
		iconPath := filepath.Join(resources, entry.Name())
		tmp, err := os.CreateTemp("", "cachepal-icon-*.png")
		if err != nil {
			continue
		}
		tmpPath := tmp.Name()
		_ = tmp.Close()
		_, err = exec.Command("sips", "-s", "format", "png", "--resampleHeightWidth", "64", "64", iconPath, "--out", tmpPath).CombinedOutput()
		out, readErr := os.ReadFile(tmpPath)
		_ = os.Remove(tmpPath)
		if err != nil || readErr != nil || len(out) == 0 || len(out) > 128*1024 {
			continue
		}
		return "data:image/png;base64," + base64.StdEncoding.EncodeToString(out)
	}
	return ""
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

// IsIgnoredOrphan 导出判断：bundle ID 是否已被用户标记为“始终忽略”。
// 供 services 层过滤残留清单（extras.AppResidues 不感知忽略名单）。
func IsIgnoredOrphan(bundleID string) bool {
	return isIgnoredOrphan(bundleID)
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
	return findLeftovers(app, nil)
}

// FindLeftoversWithIndex reuses a previously scanned installation index.
func FindLeftoversWithIndex(app App, index map[string][]string) []Leftover {
	return findLeftovers(app, index)
}

func findLeftovers(app App, index map[string][]string) []Leftover {
	home, _ := os.UserHomeDir()
	if home == "" {
		return nil
	}
	bundleID := app.BundleID
	variants := NameVariants(app.Name)
	hasSibling := SiblingInstallExists(bundleID, app.Path)
	if index != nil {
		hasSibling = HasSibling(index, bundleID, app.Path)
	}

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
		confidence, reason := "high", "Bundle ID 精确匹配"
		if kind == "name" || kind == "group" {
			confidence, reason = "medium", "名称变体或共享容器匹配"
		}
		found = append(found, Leftover{Path: path, Location: location, Kind: kind, Confidence: confidence, Reason: reason})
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
	// 兄弟安装判断仍需读取其他 bundle 的 ID，但运行状态查询已经由应用清单阶段缓存。
	home, _ := os.UserHomeDir()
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
