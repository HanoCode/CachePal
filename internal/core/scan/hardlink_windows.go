//go:build windows

package scan

import "os"

// hardLinkKey 在 Windows 上暂不去重：标准库 FileInfo 不暴露 dev+inode，
// 需要 GetFileInformationByHandle 才能取得文件索引。未去重时硬链接可能被重复计数，
// 这只影响显示的可回收大小，不影响删除安全（删除仍由 identity 复检把关）。
func hardLinkKey(fi os.FileInfo) (string, bool) {
	return "", false
}
