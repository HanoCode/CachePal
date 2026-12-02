//go:build !windows

package guard

import (
	"context"
	"os/exec"
	"strings"
)

// listProcesses 用 ps 枚举进程，macOS 与 Linux 通用。
func listProcesses(ctx context.Context) ([]string, error) {
	out, err := exec.CommandContext(ctx, "ps", "-axo", "comm=").Output()
	if err != nil {
		return nil, err
	}
	return parsePSOutput(out), nil
}

// listProcessCommandLines 用 ps 获取完整命令行，用于识别 Node 包装启动的 agent。
func listProcessCommandLines(ctx context.Context) (map[string]string, error) {
	out, err := exec.CommandContext(ctx, "ps", "-axo", "args=").Output()
	if err != nil {
		return nil, err
	}
	m := map[string]string{}
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		name := line
		if i := strings.LastIndexAny(line, `/\`); i >= 0 {
			name = line[i+1:]
		}
		m[name] = line
	}
	return m, nil
}
