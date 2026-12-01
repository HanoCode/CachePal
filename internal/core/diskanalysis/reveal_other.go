//go:build !darwin && !windows

package diskanalysis

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

func reveal(path string) string {
	if _, err := os.Stat(path); err != nil {
		return fmt.Sprintf("路径不存在: %s", path)
	}
	// 无统一文件管理器定位协议：优先 xdg-open 父目录兜底。
	target := filepath.Dir(path)
	bin := "xdg-open"
	for _, c := range []string{"xdg-open", "gio"} {
		if _, err := exec.LookPath(c); err == nil {
			bin = c
			break
		}
	}
	if err := exec.Command(bin, target).Start(); err != nil {
		return fmt.Sprintf("无法打开文件管理器: %v", err)
	}
	return ""
}
