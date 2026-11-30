//go:build !windows

package guard

import (
	"context"
	"os/exec"
)

// listProcesses 用 ps 枚举进程，macOS 与 Linux 通用。
func listProcesses(ctx context.Context) ([]string, error) {
	out, err := exec.CommandContext(ctx, "ps", "-axo", "comm=").Output()
	if err != nil {
		return nil, err
	}
	return parsePSOutput(out), nil
}
