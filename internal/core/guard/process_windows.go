//go:build windows

package guard

import (
	"context"
	"os/exec"
)

// listProcesses 用 tasklist 枚举进程。
func listProcesses(ctx context.Context) ([]string, error) {
	out, err := exec.CommandContext(ctx, "tasklist", "/FO", "CSV", "/NH").Output()
	if err != nil {
		return nil, err
	}
	return parseTasklistCSV(out)
}
