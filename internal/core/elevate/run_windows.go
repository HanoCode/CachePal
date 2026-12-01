//go:build windows

package elevate

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
)

// Run 通过 PowerShell 的 RunAs 动词触发 Windows UAC 提权。
func Run(ctx context.Context, argv []string) Result {
	if err := Validate(argv); err != nil {
		return Result{Error: err.Error()}
	}
	quoted := make([]string, 0, len(argv)-1)
	for _, arg := range argv[1:] {
		quoted = append(quoted, "'"+strings.ReplaceAll(arg, "'", "''")+"'")
	}
	exe := strings.ReplaceAll(argv[0], "'", "''")
	script := fmt.Sprintf("Start-Process -FilePath '%s' -ArgumentList @(%s) -Verb RunAs -Wait",
		exe, strings.Join(quoted, ","))
	out, err := exec.CommandContext(ctx, "powershell", "-NoProfile", "-Command", script).CombinedOutput()
	if err != nil {
		return failed(fmt.Errorf("UAC 授权或执行失败"), out)
	}
	return Result{OK: true, Output: strings.TrimSpace(string(out))}
}
