//go:build windows

package sessions

import (
	"os"
	"time"
)

func accessTimeFromInfo(fi os.FileInfo) time.Time {
	// Windows: os.FileInfo doesn't expose atime portably through Sys in the
	// same way; fall back to ModTime for session recency.
	return fi.ModTime()
}
