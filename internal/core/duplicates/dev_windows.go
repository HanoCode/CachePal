//go:build windows

package duplicates

import "os"

// Windows 下 os.FileInfo 不直接暴露设备号；禁用跨挂载点判断时保持默认行为。
func sameDev(info os.FileInfo) uint64 { return 0 }
