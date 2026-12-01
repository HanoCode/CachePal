//go:build windows

package diskanalysis

import "os"

// Windows 下 os.FileInfo 不暴露 st_blocks 与 (dev, ino)：
// 占用字节回退为逻辑大小，硬链接去重退化为不去重（结果只会偏大，不会偏小）。
// 与 dirindex 的 fail-closed 原则一致：缓存只影响快慢，不影响正确性上限。

func allocatedBytes(info os.FileInfo) int64 {
	return info.Size()
}

func devOf(info os.FileInfo) uint64 {
	return 0
}

func fileID(info os.FileInfo) (uint64, uint64, bool) {
	return 0, 0, false
}
