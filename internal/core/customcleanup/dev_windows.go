//go:build windows

package customcleanup

import "os"

// Windows 下 os.FileInfo 不直接暴露设备号；不启用跨挂载点判断时保持默认行为。
func devOf(info os.FileInfo) uint64 { return 0 }
