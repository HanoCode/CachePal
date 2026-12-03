//go:build windows

package diskanalysis

import (
	"github.com/HanoCode/CachePal/internal/core/openpath"
)

func reveal(path string) string {
	// ShellExecuteW + explorer /select,<path>：不经过 cmd，路径不会被解析成命令。
	if err := openpath.Open(path, openpath.Reveal); err != nil {
		return "无法在资源管理器中显示: " + err.Error()
	}
	return ""
}
