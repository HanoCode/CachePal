//go:build windows

package identity

import "os"

// platformCapture snapshots a file's stable identity on Windows. Windows has
// no direct dev+inode pair, but the file index (from GetFileInformationByHandle)
// serves the same TOCTOU role. This implementation uses Lstat and falls back to
// size+mtime when the index is unavailable; it is the weaker of the two paths
// and the executor compensates by also comparing size and mtime.
func platformCapture(path string) FileIdentity {
	fi, err := os.Lstat(path)
	if err != nil {
		return FileIdentity{}
	}
	return FromInfo(fi)
}

// FromInfo 复用 Lstat/DirEntry.Info 元数据，不产生额外系统调用。
func FromInfo(fi os.FileInfo) FileIdentity {
	if fi == nil {
		return FileIdentity{}
	}
	return FileIdentity{
		Size:    fi.Size(),
		ModTime: fi.ModTime(),
		// HasInode stays false: the executor verifies by path+size+mtime.
	}
}
