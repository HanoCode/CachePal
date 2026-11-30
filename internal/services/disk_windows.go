//go:build windows

package services

import "golang.org/x/sys/windows"

// diskStats returns (totalBytes, freeBytes, ok) for the volume containing the
// user's home directory via GetDiskFreeSpaceEx.
func diskStats() (total int64, free int64, ok bool) {
	home := homeDir()
	if home == "" {
		return 0, 0, false
	}
	h, err := windows.UTF16PtrFromString(home)
	if err != nil {
		return 0, 0, false
	}
	var freeAvail, totalBytes, totalFree uint64
	if err := windows.GetDiskFreeSpaceEx(h, &freeAvail, &totalBytes, &totalFree); err != nil {
		return 0, 0, false
	}
	return int64(totalBytes), int64(freeAvail), totalBytes > 0
}

// diskLabel returns a friendly name for the home volume.
func diskLabel() string { return "系统盘" }
