//go:build darwin

package elevate

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
)

// Run 通过 osascript 的系统授权对话框执行白名单命令。
// 系统密码框由 macOS 管理，应用拿不到也不保存凭据。
func Run(ctx context.Context, argv []string) Result {
	if err := Validate(argv); err != nil {
		return Result{Error: err.Error()}
	}
	script := "do shell script " + appleQuote(ShellQuote(argv)) + " with administrator privileges"
	out, err := exec.CommandContext(ctx, "osascript", "-e", script).CombinedOutput()
	if err != nil {
		return failed(fmt.Errorf("管理员授权或执行失败"), out)
	}
	return Result{OK: true, Output: strings.TrimSpace(string(out))}
}
