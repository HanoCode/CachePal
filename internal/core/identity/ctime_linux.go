//go:build linux

package identity

import (
	"syscall"
	"time"
)

// statCTime extracts the inode change time. Linux names the field Ctim.
func statCTime(st *syscall.Stat_t) time.Time {
	return time.Unix(st.Ctim.Sec, st.Ctim.Nsec)
}
