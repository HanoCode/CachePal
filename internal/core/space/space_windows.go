//go:build windows

package space

import "golang.org/x/sys/windows"

// Read 读取 path 所在卷的容量。GetDiskFreeSpaceEx 直接给出
// 「用户可用」与「总量」，已用 = 总量 - 全部可用（含配额差异）。
func Read(path string) (Usage, bool) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return Usage{}, false
	}
	var free, total, totalFree uint64
	if err := windows.GetDiskFreeSpaceEx(p, &free, &total, &totalFree); err != nil {
		return Usage{}, false
	}
	if total == 0 {
		return Usage{}, false
	}
	return Usage{
		Path:  path,
		Total: int64(total),
		Used:  int64(total - totalFree),
		Free:  int64(free),
	}, true
}
