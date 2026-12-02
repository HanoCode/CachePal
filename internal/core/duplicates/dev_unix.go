//go:build !windows

package duplicates

import "os"
import "syscall"

func sameDev(info os.FileInfo) uint64 {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Dev)
	}
	return 0
}
