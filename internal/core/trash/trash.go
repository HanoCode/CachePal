// Package trash abstracts "move to the OS trash/recycle bin" behind an
// interface. The indirection exists for two concrete reasons found in
// practice:
//
//  1. On macOS, scripting Finder headlessly times out (AppleEvent -1712), so
//     the darwin backend must move files directly rather than drive Finder.
//  2. The core engine must stay unit-testable on any host, including a Linux
//     CI machine, without touching a real trash.
//
// Implementations are chosen by build tag: trash_darwin.go, trash_windows.go,
// and trash_other.go (a dry-run, non-destructive fallback for tests).
//
// Trash never hard-deletes. Permanent deletion is a separate, explicitly
// enabled path gated by policy.
package trash

import "context"

// Trash moves paths to the operating system's trash.
type Trash interface {
	// Move sends each path to the trash. It returns an Entry for every
	// successfully moved path (OriginalPath + TrashedName, for undo) and
	// per-path errors. One path failing does not abort the others.
	Move(ctx context.Context, paths []string) (moved []Entry, err error)

	// Name identifies the backend in a report (e.g. "macOS Trash").
	Name() string

	// Available reports whether the backend is currently usable. When false
	// the caller must offer no operation rather than fall back to hard
	// delete — see the "offer nothing rather than hard-delete" rule.
	Available() bool
}

// Entry records a moved item so it can be restored later by the undo system.
type Entry struct {
	OriginalPath string `json:"original"`
	TrashedName  string `json:"trashed_name"`
	Size         int64  `json:"size"`
	MovedAt      string `json:"moved_at"`
}
