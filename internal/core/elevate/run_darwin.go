//go:build darwin

package elevate

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
)

// osascriptPath 是 macOS 系统自带的 osascript，用绝对路径避免 PATH 劫持。
const osascriptPath = "/usr/bin/osascript"

// Run 通过 osascript 的系统授权对话框执行白名单命令。
// 系统密码框由 macOS 管理，应用拿不到也不保存凭据。
func Run(ctx context.Context, argv []string) Result {
	// 先归一成系统目录的绝对路径：提权后执行的必须是系统程序，而不是
	// PATH 里第一个同名文件。
	abs, err := Normalize(argv)
	if err != nil {
		return Result{Error: err.Error()}
	}
	script := "do shell script " + appleQuote(ShellQuote(abs)) + " with administrator privileges"
	out, err := exec.CommandContext(ctx, osascriptPath, "-e", script).CombinedOutput()
	if err != nil {
		return failed(fmt.Errorf("管理员授权或执行失败"), out)
	}
	return Result{OK: true, Output: strings.TrimSpace(string(out))}
}
