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
	"os"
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

// absoluteTrustedDirs 是提权执行时唯一允许的 argv[0] 所在目录。
// 原因是 LookPath 语义：exec.Command("apt-get") 会按 PATH 查找，而 PATH 可能
// 含用户可写目录；pkexec 会把该可执行文件以 root 身份运行。因此提权前先
// 把 argv[0] 归一成系统目录里的绝对路径，找不到就直接拒绝。
var absoluteTrustedDirs = []string{"/usr/bin", "/bin", "/usr/sbin", "/sbin"}

// resolveTrusted 返回 argv[0] 在系统目录中的绝对路径。
func resolveTrusted(name string) (string, bool) {
	for _, dir := range absoluteTrustedDirs {
		p := filepath.Join(dir, name)
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() && fi.Mode().Perm()&0o111 != 0 {
			return p, true
		}
	}
	return "", false
}

// Normalize 把 argv[0] 替换为系统目录中的绝对路径（不修改入参）。
// 调用方应使用返回值执行，这样即使 PATH 被污染，提权运行的仍是系统程序。
func Normalize(argv []string) ([]string, error) {
	if err := Validate(argv); err != nil {
		return nil, err
	}
	p, ok := resolveTrusted(filepath.Base(argv[0]))
	if !ok {
		return nil, fmt.Errorf("提权命令 %s 不在系统目录中，拒绝以管理员身份运行", argv[0])
	}
	out := make([]string, len(argv))
	copy(out, argv)
	out[0] = p
	return out, nil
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
