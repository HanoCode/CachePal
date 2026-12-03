//go:build windows

package guard

import (
	"context"
	"github.com/HanoCode/CachePal/internal/core/executil"
)

// listProcesses 用 tasklist 枚举进程。
func listProcesses(ctx context.Context) ([]string, error) {
	cmd, cancel, err := executil.Command(ctx, executil.DefaultTimeout, "tasklist", "/FO", "CSV", "/NH")
	if err != nil {
		return nil, err
	}
	defer cancel()
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	return parseTasklistCSV(out)
}

// listProcessCommandLines tasklist 不提供命令行；返回空映射，走名称匹配。
func listProcessCommandLines(ctx context.Context) (map[string]string, error) {
	return nil, nil
}
