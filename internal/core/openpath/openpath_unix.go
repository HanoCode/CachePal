//go:build !darwin && !windows

package openpath

import (
	"errors"
	"os/exec"
	"path/filepath"
)

// errNoOpener 表示系统里没有可用的文件管理器打开器。
var errNoOpener = errors.New("系统中找不到 xdg-open 或 gio，无法打开文件管理器")

func filepathDir(p string) string { return filepath.Dir(p) }

// startDetached 启动进程后立即返回，并在后台回收，避免僵尸进程。
func startDetached(bin string, args ...string) error {
	cmd := exec.Command(bin, args...)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
