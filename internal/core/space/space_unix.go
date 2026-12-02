//go:build darwin || linux

package space

import "syscall"

// Read 读取 path 所在卷的容量。Bfree（含保留块）用于算已用，
// Bavail（用户可用）用于算可用：两者口径不同，混用会算出「已用 + 可用 > 总量」。
func Read(path string) (Usage, bool) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return Usage{}, false
	}
	bsize := int64(st.Bsize)
	total := int64(st.Blocks) * bsize
	used := int64(st.Blocks-st.Bfree) * bsize
	free := int64(st.Bavail) * bsize
	if total <= 0 {
		return Usage{}, false
	}
	return Usage{Path: path, Total: total, Used: used, Free: free}, true
}
