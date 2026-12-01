// Package elevate 执行规则库声明的官方系统清理命令（需操作系统级授权）。
//
// 硬约束：
//   - 调用方只能传 ruleID；argv 永远来自内置规则库，绝不接收外部命令字符串。
//   - 只开放 measure_only + no_path_delete 的系统项，且可执行文件在固定白名单内。
//   - 不经用户 shell：macOS 走 osascript 系统密码框，Linux 走 pkexec，Windows 走 RunAs。
//   - 不触碰路径删除通道；policy/clean 的 no_path_delete 双闸门继续生效。
package elevate

import (
	"fmt"
	"path/filepath"
	"strings"
)

// AllowedExecutables 是允许提权执行的官方命令白名单（basename，大小写不敏感）。
// 新增命令必须经代码审核，不能由自定义规则库直接扩展。
var AllowedExecutables = []string{
	"dism", "apt-get", "dnf", "pacman", "zypper",
	"journalctl", "coredumpctl", "flatpak", "snap",
	"softwareupdate", "tmutil", "mdutil",
}

// Result 是一次提权执行的结构化结果。
type Result struct {
	OK     bool
	Output string
	Error  string
}

// Validate 检查 argv 是否可提权执行。
func Validate(argv []string) error {
	if len(argv) == 0 {
		return fmt.Errorf("提权命令为空")
	}
	if len(argv) > 32 {
		return fmt.Errorf("提权命令参数过多")
	}
	exe := strings.ToLower(filepath.Base(argv[0]))
	allowed := false
	for _, candidate := range AllowedExecutables {
		if exe == strings.ToLower(candidate) {
			allowed = true
			break
		}
	}
	if !allowed {
		return fmt.Errorf("命令 %s 不在提权白名单", argv[0])
	}
	for _, arg := range argv {
		if strings.ContainsAny(arg, "\x00\r\n") {
			return fmt.Errorf("提权命令参数包含控制字符")
		}
	}
	return nil
}

// ShellQuote 把 argv 转成 /bin/sh 安全的单引号字符串。
// 单引号内的单引号用 '\” 断开重入，避免任何参数被 shell 解释。
func ShellQuote(argv []string) string {
	parts := make([]string, 0, len(argv))
	for _, arg := range argv {
		parts = append(parts, "'"+strings.ReplaceAll(arg, "'", `'\''`)+"'")
	}
	return strings.Join(parts, " ")
}

// appleQuote 生成 AppleScript 双引号字符串，转义反斜杠与双引号。
func appleQuote(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	return `"` + s + `"`
}

// failed 构造统一的失败结果。
func failed(err error, out []byte) Result {
	msg := err.Error()
	if s := strings.TrimSpace(string(out)); s != "" {
		msg += ": " + s
	}
	return Result{Error: msg}
}
