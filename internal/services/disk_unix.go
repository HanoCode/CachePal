//go:build darwin || linux

package services

import (
	"syscall"
)

// diskStats returns (totalBytes, freeBytes, ok) for the volume containing the
// user's home directory. Used for the dashboard disk meter. The bindings layer
// owns this because core deliberately stays free of UI/OS-glue concerns.
func diskStats() (total int64, free int64, ok bool) {
	var st syscall.Statfs_t
	home := homeDir()
	if home == "" {
		return 0, 0, false
	}
	if err := syscall.Statfs(home, &st); err != nil {
		return 0, 0, false
	}
	// Statfs_t uses different field types per OS; the multiplication is safe
	// because both are integer counts of blocks.
	total = int64(st.Blocks) * int64(st.Bsize)
	free = int64(st.Bavail) * int64(st.Bsize)
	return total, free, total > 0
}

// diskLabel returns a friendly name for the home volume.
func diskLabel() string {
	// Darwin: the boot/home volume is "Macintosh HD" by convention.
	return "Macintosh HD"
}
