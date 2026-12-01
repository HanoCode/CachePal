//go:build darwin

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
	if err := exec.Command("open", "-R", path).Start(); err != nil {
		return fmt.Sprintf("无法在访达中显示: %v", err)
	}
	return ""
}
