//go:build windows

package elevate

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Run 通过 PowerShell 的 RunAs 动词触发 Windows UAC 提权。
func Run(ctx context.Context, argv []string) Result {
	if err := Validate(argv); err != nil {
		return Result{Error: err.Error()}
	}
	// PowerShell 用绝对路径调用：它启动后以管理员权限运行系统工具，
	// 不能因为 PATH 里出现同名 powershell.exe 而被替换。
	ps, ok := resolveTrustedWindows("powershell.exe")
	if !ok {
		return Result{Error: "系统中找不到 powershell.exe，无法请求管理员授权"}
	}
	quoted := make([]string, 0, len(argv)-1)
	for _, arg := range argv[1:] {
		quoted = append(quoted, "'"+strings.ReplaceAll(arg, "'", "''")+"'")
	}
	exe := strings.ReplaceAll(argv[0], "'", "''")
	script := fmt.Sprintf("Start-Process -FilePath '%s' -ArgumentList @(%s) -Verb RunAs -Wait",
		exe, strings.Join(quoted, ","))
	out, err := exec.CommandContext(ctx, ps, "-NoProfile", "-Command", script).CombinedOutput()
	if err != nil {
		return failed(fmt.Errorf("UAC 授权或执行失败"), out)
	}
	return Result{OK: true, Output: strings.TrimSpace(string(out))}
}

// resolveTrustedWindows 在系统目录里查找 Windows 系统工具。
// 只认可 SystemRoot\System32 与 SystemRoot\Sysnative，其余一律拒绝。
func resolveTrustedWindows(name string) (string, bool) {
	root := os.Getenv("SystemRoot")
	if root == "" {
		root = `C:\Windows`
	}
	for _, dir := range []string{filepath.Join(root, "System32"), filepath.Join(root, "Sysnative")} {
		p := filepath.Join(dir, name)
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return p, true
		}
	}
	return "", false
}
