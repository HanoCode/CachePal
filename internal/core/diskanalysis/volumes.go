package diskanalysis

// Volume 是一个可分析的存储卷/挂载点。
type Volume struct {
	Name           string `json:"name"`
	MountPoint     string `json:"mountPoint"`
	TotalBytes     uint64 `json:"totalBytes"`
	AvailableBytes uint64 `json:"availableBytes"`
	UsedBytes      uint64 `json:"usedBytes"`
}

// Volumes 返回可分析卷列表，挂载点升序。由平台文件实现。
// 系统伪挂载（/System/Volumes/Data 之外的私有目录、/dev 等）不在列表中；
// 失败时返回尽力而为的部分列表，不返回错误（前端下拉允许手输路径兜底）。
func Volumes() []Volume { return listVolumes() }
