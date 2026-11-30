//go:build darwin

package identity

import (
	"syscall"
	"time"
)

// statCTime extracts the inode change time. darwin names the field Ctimespec.
func statCTime(st *syscall.Stat_t) time.Time {
	return time.Unix(st.Ctimespec.Sec, st.Ctimespec.Nsec)
}
