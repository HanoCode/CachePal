//go:build linux

package elevate

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
)

// Run 通过 pkexec 执行白名单命令。pkexec 不可用时明确失败，
// 不回退到 sudo（避免在非交互进程中卡在密码提示）。
func Run(ctx context.Context, argv []string) Result {
	// 先归一成系统目录的绝对路径：pkexec 以 root 运行该文件，不能让它来自 PATH。
	abs, err := Normalize(argv)
	if err != nil {
		return Result{Error: err.Error()}
	}
	pkexec, ok := resolveTrusted("pkexec")
	if !ok {
		return Result{Error: "系统中找不到 pkexec，无法请求管理员授权"}
	}
	out, err := exec.CommandContext(ctx, pkexec, abs...).CombinedOutput()
	if err != nil {
		return failed(fmt.Errorf("pkexec 授权或执行失败"), out)
	}
	return Result{OK: true, Output: strings.TrimSpace(string(out))}
}
