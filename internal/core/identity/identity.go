// Package identity captures a stable snapshot of a file so the executor can
// re-verify it before deletion. It is shared by scan (which captures) and
// clean (which re-checks), forming the TOCTOU defence: between the two phases
// a file may be replaced, so deleting by path alone could remove the wrong
// bytes. Comparing identity (device + inode where available, plus size and
// mtime) catches that drift and lets the executor abort just that path.
package identity

import (
	"fmt"
	"os"
	"time"
)

// FileIdentity is a frozen snapshot of a file at scan time.
type FileIdentity struct {
	Dev      uint64
	Inode    uint64
	Size     int64
	ModTime  time.Time
	CTime    time.Time
	HasInode bool
}

// IsZero reports whether the identity carries no usable snapshot. Platforms
// without inode support can still provide a valid size/mtime identity.
func (f FileIdentity) IsZero() bool {
	return f.Dev == 0 && f.Inode == 0 && f.Size == 0 && f.ModTime.IsZero() && f.CTime.IsZero()
}

// Capture takes an Lstat snapshot of path. It uses Lstat so a symbolic link's
// own identity is captured, never its target's — matching the scanner's
// no-follow invariant. On error it returns a zero identity.
func Capture(path string) FileIdentity {
	return platformCapture(path)
}

// Verify re-stats path and compares it against a snapshot taken at scan time.
// It returns an error describing the drift, or nil if the file is unchanged and
// safe to delete. This is the TOCTOU check: any drift — inode changed, file
// replaced, size or mtime moved — aborts just this path, not the whole run.
//
// When the snapshot has no inode (Windows or a capture error) verification
// fails closed: a path without a trustworthy scan-time identity is not deleted.
func Verify(path string, snap FileIdentity) error {
	live := Capture(path)
	if live.IsZero() {
		if _, err := os.Lstat(path); err != nil {
			return fmt.Errorf("path missing at execute time: %w", err)
		}
		return fmt.Errorf("cannot stat path to verify identity")
	}
	if snap.IsZero() {
		return fmt.Errorf("missing identity snapshot; refusing to delete unverified path")
	}
	if snap.HasInode && (live.Dev != snap.Dev || live.Inode != snap.Inode) {
		return fmt.Errorf("identity changed (inode %d→%d): file was replaced", snap.Inode, live.Inode)
	}
	if live.Size != snap.Size {
		return fmt.Errorf("size changed (%d→%d): file was modified since scan", snap.Size, live.Size)
	}
	if !snap.ModTime.IsZero() && !live.ModTime.Equal(snap.ModTime) {
		return fmt.Errorf("mtime changed: file was modified since scan")
	}
	if !snap.CTime.IsZero() && !live.CTime.Equal(snap.CTime) {
		return fmt.Errorf("ctime changed: file metadata or content was modified since scan")
	}
	return nil
}
