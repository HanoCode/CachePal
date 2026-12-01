//go:build windows

package diskanalysis

import (
	"fmt"
	"os"
	"os/exec"
)

func reveal(path string) string {
	if _, err := os.Stat(path); err != nil {
		return fmt.Sprintf("路径不存在: %s", path)
	}
	// explorer /select 定位父窗口并选中该项。
	if err := exec.Command("explorer", "/select,"+path).Start(); err != nil {
		return fmt.Sprintf("无法在资源管理器中显示: %v", err)
	}
	return ""
}
