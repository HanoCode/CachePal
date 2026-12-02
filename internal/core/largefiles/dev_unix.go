//go:build !windows

package largefiles

import "os"
import "syscall"

func sameDev(info os.FileInfo) uint64 {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Dev)
	}
	return 0
}
