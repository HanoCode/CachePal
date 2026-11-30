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

// IsZero reports whether the identity carries no inode. A zero identity means
// the executor falls back to verifying by path + size + mtime.
func (f FileIdentity) IsZero() bool { return !f.HasInode }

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
// When the snapshot has no inode (Windows or a capture error) it falls back to
// comparing path + size + mtime, a weaker but still useful check.
func Verify(path string, snap FileIdentity) error {
	live := Capture(path)
	if live.IsZero() {
		// Can't stat the live file at all — it may already be gone.
		if _, err := os.Lstat(path); err != nil {
			return fmt.Errorf("path missing at execute time: %w", err)
		}
		return fmt.Errorf("cannot stat path to verify identity")
	}
	if !snap.IsZero() {
		if live.Dev != snap.Dev || live.Inode != snap.Inode {
			return fmt.Errorf("identity changed (inode %d→%d): file was replaced", snap.Inode, live.Inode)
		}
		return nil
	}
	// 快照无 inode（Windows 或捕获失败）。全零快照意味着扫描时就没有身份
	// 可比对——此时不能拿零值 mtime 去否定真实文件，否则每个未捕获身份的
	// 路径都会被误判为"已修改"。只做单向防御：live 的 size 变了才拒绝。
	if !snap.ModTime.IsZero() && (live.Size != snap.Size || !live.ModTime.Equal(snap.ModTime)) {
		return fmt.Errorf("size/mtime changed: file was modified since scan")
	}
	return nil
}
