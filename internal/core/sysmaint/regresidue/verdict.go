//go:build !js

// 铁证四条件判定与命令解析是纯函数（不碰注册表），跨平台编译，
// 便于本机（macOS）直接跑单测；Windows 专属的 Scan/Delete 在 _windows 文件。

package regresidue

import (
	"os"
	"strings"
)

// systemDirs 是拒绝清理的系统目录（小写包含匹配，任意盘符成立——light-c 同款）。
var systemDirs = []string{
	`\windows\system32`,
	`\windows\syswow64`,
	`\windows\system\`,
	`\windows\winsxs`,
	`\windows\servicing`,
	`\windows\assembly`,
}

// systemExes 是拒绝清理的系统关键进程名（light-c 名单全量）。
var systemExes = map[string]bool{
	"rundll32.exe": true, "svchost.exe": true, "cmd.exe": true,
	"powershell.exe": true, "regsvr32.exe": true, "winlogon.exe": true,
	"taskmgr.exe": true, "conhost.exe": true, "smss.exe": true,
	"spoolsv.exe": true, "dllhost.exe": true,
}

// KnownEnvVars 是注册表命令中允许展开的环境变量白名单（light-c 同款语义：
// 未知变量保留原样，交给「文件不存在」判定处理，不会误放行）。
var KnownEnvVars = []string{
	"SystemRoot", "PROGRAMFILES", "PROGRAMFILES(X86)", "PROGRAMDATA",
	"USERPROFILE", "APPDATA", "LOCALAPPDATA", "TEMP", "TMP",
}

// ExpandEnvVars 展开白名单环境变量；未知变量原样保留。
// SystemRoot 特殊处理为 %SystemRoot%\System32 兜底（light-c 默认 C:\Windows）。
func ExpandEnvVars(s string) string {
	for _, v := range KnownEnvVars {
		token := "%" + v + "%"
		if !strings.Contains(s, token) {
			continue
		}
		val := os.Getenv(v)
		if val == "" && strings.EqualFold(v, "SystemRoot") {
			val = `C:\Windows`
		}
		if val == "" && strings.EqualFold(v, "USERPROFILE") {
			val = `C:\Users\Default`
		}
		if val == "" && (strings.EqualFold(v, "TEMP") || strings.EqualFold(v, "TMP")) {
			val = `C:\Windows\Temp`
		}
		s = strings.ReplaceAll(s, token, val)
	}
	return s
}

// ExtractExePath 从 shell\open\command 命令串提取 exe 路径：
// 带引号取引号内；否则取首 token（去尾逗号）。非 exe 形态返回空。
func ExtractExePath(command string) string {
	command = strings.TrimSpace(command)
	if command == "" {
		return ""
	}
	var candidate string
	if strings.HasPrefix(command, `"`) {
		if end := strings.Index(command[1:], `"`); end >= 0 {
			candidate = command[1 : end+1]
		}
	} else {
		candidate = strings.TrimSuffix(strings.Fields(command)[0], ",")
	}
	if looksLikeExePath(candidate) {
		return candidate
	}
	return ""
}

// looksLikeExePath 粗判是否像 exe 路径（含 .exe 后缀或至少有路径分隔符）。
func looksLikeExePath(p string) bool {
	if p == "" {
		return false
	}
	lower := strings.ToLower(p)
	return strings.HasSuffix(lower, ".exe") || strings.Contains(p, `\`) || strings.Contains(p, "/")
}

// DefinitelySafeToDelete 铁证四条件（全部通过才列为候选；任何不确定返回 false）：
//  1. 路径非空；
//  2. 关联 exe 在磁盘上不存在（存在 = 程序可能仍在使用）；
//  3. 路径不在系统目录（任意盘符）；
//  4. 文件名不是系统关键进程。
func DefinitelySafeToDelete(extractedPath string) bool {
	// 条件1：路径非空。
	if strings.TrimSpace(extractedPath) == "" {
		return false
	}
	// 条件2：文件必须不存在。任何 stat 错误（权限、网络盘断开、I/O）都
	// 视为不确定，安全优先于列出候选。
	if _, err := os.Stat(extractedPath); err == nil || !os.IsNotExist(err) {
		return false
	}
	// 条件3：不在系统目录。
	lower := strings.ToLower(extractedPath)
	for _, dir := range systemDirs {
		if strings.Contains(lower, dir) {
			return false
		}
	}
	// 条件4：不是系统关键进程。
	base := strings.ToLower(filepath_Base(extractedPath))
	if systemExes[base] {
		return false
	}
	return true
}

// filepath_Base 取 basename（避免每处 import path/filepath 的冗长）。
func filepath_Base(p string) string {
	i := strings.LastIndexAny(p, `\/`)
	if i < 0 {
		return p
	}
	return p[i+1:]
}
