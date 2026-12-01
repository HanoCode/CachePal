//go:build linux

package sessions

import (
	"os"
	"syscall"
	"time"
)

func accessTimeFromInfo(fi os.FileInfo) time.Time {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return fi.ModTime()
	}
	return time.Unix(st.Atim.Sec, st.Atim.Nsec)
}
