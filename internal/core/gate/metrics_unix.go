//go:build darwin || linux

package gate

import (
	"context"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/HanoCode/CachePal/internal/core/executil"
)

// freeBytes returns available bytes on the home volume.
func freeBytes() (int64, bool) {
	var st syscall.Statfs_t
	if err := syscall.Statfs("/", &st); err != nil {
		return 0, false
	}
	return int64(st.Bavail) * int64(st.Bsize), true
}

// loadAvg returns the 1-minute system load average. On Linux it reads
// /proc/loadavg; on macOS it asks sysctl (short timeout, best effort).
func loadAvg() (float64, bool) {
	if s, err := readProcLoad(); err == nil {
		return s, true
	}
	out, err := executil.Run(context.Background(), 2*time.Second, "sysctl", "-n", "vm.loadavg")
	if err != nil {
		return 0, false
	}
	// Format: { 1.23 4.56 7.89 }
	fields := strings.Fields(string(out))
	if len(fields) < 2 {
		return 0, false
	}
	v, err := strconv.ParseFloat(fields[1], 64)
	return v, err == nil
}
