//go:build darwin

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
	return time.Unix(st.Atimespec.Sec, st.Atimespec.Nsec)
}
