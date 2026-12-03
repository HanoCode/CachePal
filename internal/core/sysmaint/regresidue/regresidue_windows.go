//go:build windows

package regresidue

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows/registry"

	"github.com/HanoCode/CachePal/internal/core/executil"
)

// hKCRApplications 是扫描范围（只碰这一个键）。
const hKCRApplications = `Applications`

// Scan 只读枚举 HKCR\Applications，输出铁证四条件全过的残留。
// 全量枚举不中途截断（light-c 明确修过「扫到 N 条静默 break」的缺陷）；
// 按 exe 合并条目（同一 exe 的多个应用键进 RelatedPaths，备份删除一并处理）。
func Scan() ([]Entry, error) {
	key, err := registry.OpenKey(registry.CLASSES_ROOT, hKCRApplications, registry.QUERY_VALUE|registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return nil, fmt.Errorf("无法打开 HKCR\\Applications: %w", err)
	}
	defer key.Close()

	names, err := key.ReadSubKeyNames(-1)
	if err != nil {
		return nil, err
	}

	// 按 exe 小写索引合并条目（light-c 同款）。
	var entries []Entry
	seenExe := make(map[string]int)
	for _, appName := range names {
		appKey, err := registry.OpenKey(registry.CLASSES_ROOT, hKCRApplications+`\`+appName, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		cmd, _, err := appKey.GetStringValue(`shell\open\command`)
		appKey.Close()
		if err != nil {
			continue // 无 open\command 的键不是文件关联残留目标
		}
		exe := ExpandEnvVars(ExtractExePath(cmd))
		if !DefinitelySafeToDelete(exe) {
			continue // 铁证四条件任一不过 → 不输出
		}
		keyPath := fmt.Sprintf(`HKEY_CLASSES_ROOT\%s\%s`, hKCRApplications, appName)
		exeLower := strings.ToLower(exe)
		if idx, ok := seenExe[exeLower]; ok {
			entries[idx].RelatedPaths = append(entries[idx].RelatedPaths, keyPath)
			continue
		}
		seenExe[exeLower] = len(entries)
		entries = append(entries, Entry{
			Path:           keyPath,
			Name:           appName,
			AssociatedPath: exe,
			Issue:          fmt.Sprintf("关联的可执行文件不存在: %s", exe),
		})
	}
	return entries, nil
}

// ExportBackup 把全部待删键经 reg.exe export 备份为单个 .reg 文件
// （可双击恢复）。任一键导出失败即整体失败（备份先行是删除的前置条件）。
func ExportBackup(entries []Entry, backupDir string) (string, error) {
	if len(entries) == 0 {
		return "", fmt.Errorf("没有待备份的条目")
	}
	if err := os.MkdirAll(backupDir, 0o755); err != nil {
		return "", fmt.Errorf("创建备份目录失败: %w", err)
	}
	backupFile := filepath.Join(backupDir,
		fmt.Sprintf("cachepal_registry_backup_%s.reg", time.Now().Format("20060102_150405")))

	var sb strings.Builder
	sb.WriteString("Windows Registry Editor Version 5.00\n\n")
	sb.WriteString("; CachePal 注册表备份 — " + time.Now().Format("2006-01-02 15:04:05") + "\n")
	sb.WriteString(fmt.Sprintf("; 条目数: %d, 如需恢复请双击此文件\n\n", len(entries)))

	for _, e := range entries {
		keys := append([]string{e.Path}, e.RelatedPaths...)
		for _, k := range keys {
			content, err := regExport(k)
			if err != nil {
				// 任何键备份失败 → 整体失败，不产出半份备份（fail-closed）。
				return "", fmt.Errorf("导出 %s 失败: %w", k, err)
			}
			sb.WriteString(content)
			sb.WriteString("\n")
		}
	}
	if err := os.WriteFile(backupFile, []byte(sb.String()), 0o644); err != nil {
		return "", fmt.Errorf("写入备份文件失败: %w", err)
	}
	return backupFile, nil
}

// regExport 用 reg.exe export 导出单键；返回 .reg 内容片段。
func regExport(keyPath string) (string, error) {
	regSubpath := toRegExeFormat(keyPath)
	tmp, err := os.CreateTemp("", "cachepal_reg_export_*.reg")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	tmp.Close()
	defer os.Remove(tmpName)

	out, err := executil.Run(context.Background(), 30*time.Second, "reg", "export", regSubpath, tmpName, "/y")
	if err != nil {
		return "", fmt.Errorf("%s: %s", strings.TrimSpace(string(out)), err)
	}
	data, err := os.ReadFile(tmpName)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// toRegExeFormat 把 HKEY_CLASSES_ROOT 前缀换成 reg.exe 接受的 HKCR 缩写。
func toRegExeFormat(keyPath string) string {
	return strings.Replace(keyPath, "HKEY_CLASSES_ROOT", "HKCR", 1)
}

// DeleteAll 在备份成功后逐键删除。**备份失败绝不删除任何键**（fail-closed）。
func DeleteAll(entries []Entry) DeleteResult {
	if len(entries) == 0 {
		return DeleteResult{OK: false, Message: "没有待删除的条目"}
	}
	backupDir, err := cachePalDataDir()
	if err != nil {
		return DeleteResult{OK: false, Message: "无法确定备份目录: " + err.Error()}
	}
	backupFile, err := ExportBackup(entries, backupDir)
	if err != nil {
		// 备份先行是硬前置：失败 → 整批拒绝。
		return DeleteResult{OK: false, Message: "备份失败，已拒绝删除: " + err.Error()}
	}

	for _, e := range entries {
		keys := append([]string{e.Path}, e.RelatedPaths...)
		for _, k := range keys {
			if out, err := executil.Run(context.Background(), 30*time.Second, "reg", "delete", toRegExeFormat(k), "/f"); err != nil {
				return DeleteResult{OK: false, BackupReg: backupFile,
					Message: fmt.Sprintf("删除 %s 失败: %s", k, strings.TrimSpace(string(out)))}
			}
		}
	}
	return DeleteResult{OK: true, BackupReg: backupFile,
		Message: fmt.Sprintf("已删除 %d 个条目，备份: %s", len(entries), backupFile)}
}

// cachePalDataDir 返回备份目录（%APPDATA%\CachePal\registry-backups）。
func cachePalDataDir() (string, error) {
	appdata := os.Getenv("APPDATA")
	if appdata == "" {
		return "", fmt.Errorf("APPDATA 未设置")
	}
	return filepath.Join(appdata, "CachePal", "registry-backups"), nil
}

// 保持 unsafe 引用（winreg syscall 封装备用）。
var _ = unsafe.Pointer(nil)
