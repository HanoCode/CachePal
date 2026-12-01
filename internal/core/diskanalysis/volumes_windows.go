//go:build windows

package diskanalysis

import (
	"sort"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// listVolumes 枚举本地固定磁盘（A-Z 盘符，DRIVE_FIXED）。
// 可移动/网络盘不进入分析范围（热拔与断连会造成不可比快照）。
func listVolumes() []Volume {
	drives, err := windows.GetLogicalDrives()
	if err != nil || drives == 0 {
		return nil
	}
	vols := []Volume{}
	for c := 'A'; c <= 'Z'; c++ {
		mask := uint32(1) << (c - 'A')
		if drives&mask == 0 {
			continue
		}
		root := string(c) + `:\`
		rootPtr, err := windows.UTF16PtrFromString(root)
		if err != nil || windows.GetDriveType(rootPtr) != windows.DRIVE_FIXED {
			continue
		}
		var free, total, totalFree uint64
		if err := windows.GetDiskFreeSpaceEx(rootPtr, &free, &total, &totalFree); err != nil {
			continue
		}
		label := make([]uint16, windows.MAX_PATH+1)
		_ = windows.GetVolumeInformation(rootPtr, &label[0], uint32(len(label)), nil, nil, nil, nil, 0)
		name := strings.TrimSpace(windows.UTF16ToString(label))
		if name == "" {
			name = root
		}
		used := total
		if used < free {
			used = 0
		} else {
			used -= free
		}
		vols = append(vols, Volume{
			Name:           name,
			MountPoint:     root,
			TotalBytes:     total,
			UsedBytes:      used,
			AvailableBytes: free,
		})
	}
	sort.Slice(vols, func(i, j int) bool { return vols[i].MountPoint < vols[j].MountPoint })
	return vols
}

var _ = unsafe.Pointer(nil)
