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
	if err := Validate(argv); err != nil {
		return Result{Error: err.Error()}
	}
	out, err := exec.CommandContext(ctx, "pkexec", argv...).CombinedOutput()
	if err != nil {
		return failed(fmt.Errorf("pkexec 授权或执行失败"), out)
	}
	return Result{OK: true, Output: strings.TrimSpace(string(out))}
}
