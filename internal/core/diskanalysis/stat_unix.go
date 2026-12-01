//go:build !windows

package diskanalysis

import (
	"os"
	"syscall"
)

// allocatedBytes 返回 du 语义的占用字节（st_blocks*512）。
// blocks 为 0 时（稀疏探测失败、部分网络文件系统）回退逻辑大小。
func allocatedBytes(info os.FileInfo) int64 {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		b := int64(st.Blocks) * 512
		if b > 0 {
			return b
		}
	}
	return info.Size()
}

// devOf 返回文件所在设备的设备号，用于挂载点边界判断。
func devOf(info os.FileInfo) uint64 {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Dev)
	}
	return 0
}

// fileID 返回硬链接身份 (dev, ino)；非硬链接文件返回 false。
func fileID(info os.FileInfo) (uint64, uint64, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Nlink < 2 {
		return 0, 0, false
	}
	return uint64(st.Dev), uint64(st.Ino), true
}
