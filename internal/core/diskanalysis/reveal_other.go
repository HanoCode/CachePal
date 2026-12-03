//go:build !darwin && !windows

package diskanalysis

import (
	"github.com/HanoCode/CachePal/internal/core/openpath"
)

func reveal(path string) string {
	// 无统一文件管理器定位协议：打开父目录兜底（openpath 内部处理）。
	if err := openpath.Open(path, openpath.Reveal); err != nil {
		return "无法打开文件管理器: " + err.Error()
	}
	return ""
}
