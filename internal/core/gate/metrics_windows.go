//go:build windows

package gate

import (
	"golang.org/x/sys/windows"
	"os"
)

func freeBytes() (int64, bool) {
	home, err := os.UserHomeDir()
	if err != nil {
		return 0, false
	}
	p, err := windows.UTF16PtrFromString(home)
	if err != nil {
		return 0, false
	}
	var free, total, totalFree uint64
	if err := windows.GetDiskFreeSpaceEx(p, &free, &total, &totalFree); err != nil {
		return 0, false
	}
	return int64(free), total > 0
}

// Windows load average is not exposed by the standard library; skip the
// metric rather than guess.
func loadAvg() (float64, bool) { return 0, false }
