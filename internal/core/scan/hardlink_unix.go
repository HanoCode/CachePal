//go:build !windows

package scan

import (
	"fmt"
	"os"
	"syscall"
)

// hardLinkKey 返回普通文件的 (dev, inode) 键，用于识别指向同一份数据的硬链接。
// 只对 nlink>1 的文件返回键：单链接文件不可能重复，无需记录，也省内存。
func hardLinkKey(_ string, fi os.FileInfo) (string, bool) {
	if !fi.Mode().IsRegular() {
		return "", false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || st.Nlink <= 1 {
		return "", false
	}
	return fmt.Sprintf("%d:%d", uint64(st.Dev), uint64(st.Ino)), true
}
