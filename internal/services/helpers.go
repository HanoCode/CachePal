package services

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"time"
)

// timeNow is a seam for the current time, kept separate so it can be reasoned
// about / swapped in tests.
func timeNow() time.Time { return time.Now() }

// timeSince is a seam for elapsed-time measurement, paired with timeNow.
func timeSince(start time.Time) time.Duration { return time.Since(start) }

// homeDir returns the user's home directory, or "" if unresolvable. "~" in the
// rule files expands against this single source of truth.
func homeDir() string {
	h, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return h
}

// newTaskID returns a short random id used to scope tasks and undo tokens.
func newTaskID() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "t" + hex.EncodeToString([]byte{byte(timeNow().UnixNano())})
	}
	return hex.EncodeToString(b)
}
