// Package space 读取一个卷的总量/已用/可用字节。
//
// 归因账本需要「磁盘到底用了多少」这个分母，而 diskusage 包只回答单文件的
// 占用语义，不含卷容量。这里按平台补齐，失败时返回 ok=false，由上层降级
// 成「只报已归因部分」，而不是编一个数字。
package space

// Usage 是一个卷的容量事实。
type Usage struct {
	// Path 是被查询的路径（卷由它推断）。
	Path string `json:"path"`
	// Total 是卷总容量。
	Total int64 `json:"totalBytes"`
	// Used 是已用字节（Total - 非特权可用块），与 Finder/df 的口径一致。
	Used int64 `json:"usedBytes"`
	// Free 是当前用户可用字节（保留块不计入）。
	Free int64 `json:"freeBytes"`
}
