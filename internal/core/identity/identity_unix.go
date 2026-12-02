//go:build !windows

package identity

import (
	"os"
	"syscall"
)

// platformCapture snapshots a file's stable identity on Unix: device + inode,
// size, and both timestamps. It uses Lstat so a symbolic link's own identity is
// captured, never its target's — matching the scanner's no-follow invariant.
//
// Deleting by (dev, inode) is the strongest TOCTOU check: if a file is replaced
// between plan and clean, its inode differs and the executor aborts that path
// rather than deleting the wrong bytes.
func platformCapture(path string) FileIdentity {
	fi, err := os.Lstat(path)
	if err != nil {
		return FileIdentity{} // zero identity => executor verifies by path+size+mtime
	}
	return FromInfo(fi)
}

// FromInfo 复用 Lstat/DirEntry.Info 元数据，不产生额外系统调用。
func FromInfo(fi os.FileInfo) FileIdentity {
	if fi == nil {
		return FileIdentity{}
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		// Platform has no Stat_t on Unix (shouldn't happen); fall back.
		return FileIdentity{Size: fi.Size(), ModTime: fi.ModTime()}
	}
	return FileIdentity{
		Dev:      uint64(st.Dev),
		Inode:    st.Ino,
		Size:     fi.Size(),
		ModTime:  fi.ModTime(),
		CTime:    statCTime(st),
		HasInode: true,
	}
}
