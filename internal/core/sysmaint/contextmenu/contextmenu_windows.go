//go:build windows

package contextmenu

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/HanoCode/CachePal/internal/core/executil"
)

const (
	classesHKLM = `SOFTWARE\Classes`
	classesHKCU = `Software\Classes`
)

// SHLoadIndirectString 解析 MUIVerb 的 @path,-id 间接字符串（纯 WinAPI，无 cgo）。
var (
	shlwapiDLL               = syscall.NewLazyDLL("shlwapi.dll")
	procSHLoadIndirectString = shlwapiDLL.NewProc("SHLoadIndirectStringW")
	shell32DLL               = syscall.NewLazyDLL("shell32.dll")
	procSHChangeNotify       = shell32DLL.NewProc("SHChangeNotify")
)

const (
	shcneAssocChanged = 0x08000000
	shcnfIDList       = 0x0000
)

func resolveIndirectString(raw string) string {
	if !strings.HasPrefix(raw, "@") {
		return raw
	}
	src, err := windows.UTF16PtrFromString(ExpandEnvVars(raw))
	if err != nil {
		return raw
	}
	out := make([]uint16, 512)
	ret, _, _ := procSHLoadIndirectString.Call(
		uintptr(unsafe.Pointer(src)),
		uintptr(unsafe.Pointer(&out[0])),
		uintptr(len(out)),
		0,
	)
	if ret != 0 { // HRESULT S_OK = 0
		return raw
	}
	for i, c := range out {
		if c == 0 {
			return string(utf16.Decode(out[:i]))
		}
	}
	return raw
}

// Scan 只读枚举 HKLM / HKCU 下全部右键菜单位置，三态分类后按「失效优先」排序。
func Scan(ctx context.Context) (ScanResult, error) {
	start := time.Now()
	var entries []Entry

	for _, hive := range []struct {
		key   registry.Key
		name  string
		path  string
		admin bool
	}{
		{registry.LOCAL_MACHINE, "HKLM", classesHKLM, true},
		{registry.CURRENT_USER, "HKCU", classesHKCU, false},
	} {
		if err := ctx.Err(); err != nil {
			return ScanResult{}, err
		}
		root, err := registry.OpenKey(hive.key, hive.path, registry.QUERY_VALUE|registry.ENUMERATE_SUB_KEYS)
		if err != nil {
			continue // 常见：当前用户无 HKLM 读权限
		}
		for _, target := range ScanTargets {
			if err := ctx.Err(); err != nil {
				root.Close()
				return ScanResult{}, err
			}
			rel := target.RelPath
			full := hive.path + `\` + rel
			shellKey, err := registry.OpenKey(root, rel, registry.QUERY_VALUE|registry.ENUMERATE_SUB_KEYS)
			if err != nil {
				continue
			}
			scanShellKey(ctx, shellKey, hive.name, full, target.Scope, hive.admin, &entries)
			shellKey.Close()
		}
		root.Close()
	}

	entries = deduplicate(entries)
	sort.SliceStable(entries, func(i, j int) bool {
		ri, rj := StatusRank(entries[i].ExeStatus), StatusRank(entries[j].ExeStatus)
		if ri != rj {
			return ri < rj
		}
		return strings.ToLower(entries[i].DisplayName) < strings.ToLower(entries[j].DisplayName)
	})

	invalid := 0
	for _, e := range entries {
		if e.ExeStatus == ExeMissing {
			invalid++
		}
	}
	return ScanResult{
		Entries:        entries,
		InvalidCount:   invalid,
		ScanDurationMS: time.Since(start).Milliseconds(),
	}, nil
}

func scanShellKey(ctx context.Context, shellKey registry.Key, hiveName, fullPath, scope string, needsAdmin bool, entries *[]Entry) {
	names, err := shellKey.ReadSubKeyNames(-1)
	if err != nil {
		return
	}
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return
		}
		subpath := fullPath + `\` + name
		entryKey, err := registry.OpenKey(shellKey, name, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		if entry := buildEntry(entryKey, name, hiveName+`\`+subpath, hiveName, subpath, scope, needsAdmin); entry != nil {
			*entries = append(*entries, *entry)
		}
		entryKey.Close()
	}
}

func buildEntry(key registry.Key, keyName, displayPath, regRoot, regSubpath, scope string, needsAdmin bool) *Entry {
	// 显示名：MUIVerb 优先（可能是 @path,-id 间接串），其次默认值，最后键名。
	displayRaw, _, err := key.GetStringValue("MUIVerb")
	if err != nil {
		displayRaw, _, err = key.GetStringValue("")
	}
	displayRaw = strings.TrimSpace(displayRaw)
	if displayRaw == "" {
		displayRaw = keyName
	}
	displayName := resolveIndirectString(displayRaw)

	iconPath, _, _ := key.GetStringValue("Icon")
	command := readCommand(key)
	lowerSubpath := strings.ToLower(regSubpath)
	isCOM := IsCOMHandlerPath(lowerSubpath)

	exePath := ""
	if isCOM {
		exePath = resolveHandlerDLL(key, keyName)
	} else {
		exePath = ExtractExePath(command)
	}
	status := ClassifyExeStatus(exePath)

	// COM 处理器默认系统保护；但处理器 DLL 已不在的是卸载残留，允许清理。
	protected := isCOM && status != ExeMissing
	risk := "safe"
	if protected {
		risk = "danger"
	} else if needsAdmin {
		risk = "caution"
	}

	return &Entry{
		ID:                regRoot + "||" + regSubpath,
		DisplayName:       displayName,
		KeyName:           keyName,
		RegistryPath:      displayPath,
		RegRoot:           regRoot,
		RegSubpath:        regSubpath,
		Scope:             scope,
		IconPath:          iconPath,
		Command:           command,
		ExePath:           exePath,
		ExeStatus:         status,
		NeedsAdmin:        needsAdmin,
		IsSystemProtected: protected,
		RiskLevel:         risk,
	}
}

func readCommand(key registry.Key) string {
	cmdKey, err := registry.OpenKey(key, "command", registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer cmdKey.Close()
	cmd, _, err := cmdKey.GetStringValue("")
	if err != nil {
		return ""
	}
	return cmd
}

// resolveHandlerDLL 从 CLSID 解析 COM 处理器实际加载的 DLL；HKCU 优先于 HKLM，与 Windows 覆盖顺序一致。
func resolveHandlerDLL(entryKey registry.Key, keyName string) string {
	defaultValue, _, _ := entryKey.GetStringValue("")
	clsid := HandlerClsid(keyName, defaultValue)
	if clsid == "" {
		return ""
	}
	for _, hive := range []struct {
		key  registry.Key
		path string
	}{
		{registry.CURRENT_USER, `Software\Classes\CLSID\` + clsid + `\InprocServer32`},
		{registry.LOCAL_MACHINE, `SOFTWARE\Classes\CLSID\` + clsid + `\InprocServer32`},
	} {
		k, err := registry.OpenKey(hive.key, hive.path, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		dll, _, err := k.GetStringValue("")
		k.Close()
		if err != nil {
			continue
		}
		if resolved := ResolveBareModule(ExpandEnvVars(strings.TrimSpace(dll))); resolved != "" {
			return resolved
		}
	}
	return ""
}

// deduplicate 同一子路径在 HKCU / HKLM 各有一份时只留一条：失效优先，其次 HKCU 覆盖 HKLM。
func deduplicate(entries []Entry) []Entry {
	best := make(map[string]Entry, len(entries))
	var order []string
	for _, e := range entries {
		key := strings.ToLower(e.RegSubpath)
		existing, ok := best[key]
		if !ok {
			order = append(order, key)
			best[key] = e
			continue
		}
		replace := false
		switch {
		case existing.ExeStatus == ExeMissing:
		case e.ExeStatus == ExeMissing:
			replace = true
		default:
			replace = existing.RegRoot == "HKLM" && e.RegRoot == "HKCU"
		}
		if replace {
			best[key] = e
		}
	}
	out := make([]Entry, 0, len(order))
	for _, key := range order {
		out = append(out, best[key])
	}
	return out
}

// Delete 先备份全部待删键（任一键失败整批拒绝），再逐条删除并通知外壳刷新。
func Delete(reqs []DeleteRequest) DeleteResult {
	result := DeleteResult{Details: make([]DeleteDetail, 0, len(reqs))}
	if len(reqs) == 0 {
		return result
	}

	// 删除前逐条现查复判：目标已存在 / 判不出 / 不在白名单 → 整批拒绝。
	targets := make([]string, 0, len(reqs))
	for _, req := range reqs {
		if !IsDeletableSubpath(strings.ToLower(req.RegSubpath)) {
			return DeleteResult{Details: result.Details, Message: "不在允许清理的右键菜单位置内，已拒绝删除: " + req.RegSubpath}
		}
		hive, ok := hiveFor(req.RegRoot)
		if !ok {
			return DeleteResult{Details: result.Details, Message: "不支持的注册表根: " + req.RegRoot}
		}
		key, err := registry.OpenKey(hive, req.RegSubpath, registry.QUERY_VALUE)
		if err != nil {
			return DeleteResult{Details: result.Details, Message: "无法读取条目（可能已被删除，请重新扫描）: " + req.RegSubpath}
		}
		exePath := ""
		if IsCOMHandlerPath(strings.ToLower(req.RegSubpath)) {
			exePath = resolveHandlerDLL(key, filepath.Base(req.RegSubpath))
		} else {
			exePath = ExtractExePath(readCommand(key))
		}
		key.Close()
		status := ClassifyExeStatus(exePath)
		if status != ExeMissing {
			return DeleteResult{Details: result.Details, Message: "条目目标仍存在或无法判定，已拒绝删除: " + req.RegSubpath}
		}
		targets = append(targets, req.RegRoot+`\`+req.RegSubpath)
	}

	dir, err := BackupDir()
	if err != nil {
		return DeleteResult{Details: result.Details, Message: "无法确定备份目录: " + err.Error()}
	}
	backupFile, err := exportBackup(targets, dir)
	if err != nil {
		return DeleteResult{Details: result.Details, Message: "备份失败，已拒绝删除: " + err.Error()}
	}
	result.BackupReg = backupFile

	for _, req := range reqs {
		out, err := executil.Run(context.Background(), 30*time.Second, "reg", "delete", req.RegRoot+`\`+req.RegSubpath, "/f")
		if err != nil {
			result.FailedCount++
			result.Details = append(result.Details, DeleteDetail{
				ID: req.ID, Success: false,
				Error: fmt.Sprintf("%s: %s", strings.TrimSpace(string(out)), err),
			})
			continue
		}
		result.DeletedCount++
		result.Details = append(result.Details, DeleteDetail{ID: req.ID, Success: true})
	}

	if result.DeletedCount > 0 {
		// 只发外壳变更通知，不结束 explorer.exe（那会连带任务栏扩展一起重启）。
		procSHChangeNotify.Call(uintptr(shcneAssocChanged), uintptr(shcnfIDList), 0, 0)
	}
	return result
}

func hiveFor(root string) (registry.Key, bool) {
	switch root {
	case "HKCU":
		return registry.CURRENT_USER, true
	case "HKLM":
		return registry.LOCAL_MACHINE, true
	default:
		return 0, false
	}
}

// BackupDir 返回 %APPDATA%\CachePal\contextmenu-backups。
func BackupDir() (string, error) {
	appdata := os.Getenv("APPDATA")
	if appdata == "" {
		return "", fmt.Errorf("APPDATA 未设置")
	}
	return filepath.Join(appdata, "CachePal", "contextmenu-backups"), nil
}

// exportBackup 把全部待删键导出到一个 .reg；任一键导出失败即整体失败（fail-closed）。
func exportBackup(keys []string, dir string) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("创建备份目录失败: %w", err)
	}
	path := filepath.Join(dir, fmt.Sprintf("cachepal_contextmenu_backup_%s.reg", time.Now().Format("20060102_150405")))

	var sb strings.Builder
	sb.WriteString("Windows Registry Editor Version 5.00\n\n")
	sb.WriteString("; CachePal 右键菜单清理备份 — " + time.Now().Format("2006-01-02 15:04:05") + "\n")
	sb.WriteString(fmt.Sprintf("; 键数: %d, 如需恢复请双击此文件\n\n", len(keys)))
	for _, key := range keys {
		tmp, err := os.CreateTemp("", "cachepal_ctx_export_*.reg")
		if err != nil {
			return "", err
		}
		tmpName := tmp.Name()
		tmp.Close()
		out, err := executil.Run(context.Background(), 30*time.Second, "reg", "export", key, tmpName, "/y")
		if err != nil {
			os.Remove(tmpName)
			return "", fmt.Errorf("导出 %s 失败: %s: %w", key, strings.TrimSpace(string(out)), err)
		}
		data, err := os.ReadFile(tmpName)
		os.Remove(tmpName)
		if err != nil {
			return "", fmt.Errorf("读取 %s 备份失败: %w", key, err)
		}
		sb.Write(data)
		sb.WriteString("\n")
	}
	if err := os.WriteFile(path, []byte(sb.String()), 0o644); err != nil {
		return "", fmt.Errorf("写入备份文件失败: %w", err)
	}
	return path, nil
}
