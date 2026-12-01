// Package diskusage 在「逻辑大小」之上补一层「磁盘占用语义」：稀疏文件、
// APFS 写时复制克隆、硬链接都会让 st_size 与真实可释放空间不一致。
//
// 本包只读，不删除任何东西。它回答两个问题：
//  1. 这个文件实际占多少块（st_blocks*512），稀疏比例多少；
//  2. 对一组内容相同的文件，单独删掉其中一个预计能释放多少。
//
// 非 macOS 或非 APFS 卷上，克隆信息不可得，Probe 返回 CloneKnown=false，
// 估算退化为「已分配大小」口径，不报错、不中断上层流程。
package diskusage

import "fmt"

// SchemaVersion 是 JSON 输出的结构版本。
const SchemaVersion = 1

// FileUsage 是单个文件的磁盘占用事实。
type FileUsage struct {
	Path string `json:"path"`
	// LogicalBytes 是 st_size。
	LogicalBytes int64 `json:"logicalBytes"`
	// AllocatedBytes 是 st_blocks*512（Windows 为簇对齐后的分配大小）。
	AllocatedBytes int64 `json:"allocatedBytes"`
	// SparseRatio = 1 - Allocated/Logical，下限 0。0.9 表示 90% 是空洞。
	SparseRatio float64 `json:"sparseRatio"`
	Sparse      bool    `json:"sparse"`

	// 以下字段仅在 CloneKnown=true 时有意义（macOS APFS）。
	CloneKnown bool   `json:"cloneKnown"`
	CloneID    uint64 `json:"cloneId,omitempty"`
	CloneRefs  uint32 `json:"cloneRefs,omitempty"`
	// PrivateBytes 是该文件不与任何克隆共享的块（ATTR_CMNEXT_PRIVATESIZE），
	// 即单独删除它时内核报告的可释放上限。
	PrivateBytes int64 `json:"privateBytes,omitempty"`
	MayShare     bool  `json:"mayShareBlocks,omitempty"`
	SharesAll    bool  `json:"sharesAllBlocks,omitempty"`

	// HardLinks 是 st_nlink；>1 时删除一条路径不释放任何块。
	HardLinks uint64 `json:"hardLinks"`
	Dev       uint64 `json:"dev"`
	Inode     uint64 `json:"inode"`
}

// VolumeInfo 描述文件所在卷，用于判定降级。
type VolumeInfo struct {
	FSType string `json:"fsType"`
	APFS   bool   `json:"apfs"`
	// CloneAware 为 true 表示 Probe 能给出克隆信息。
	CloneAware bool `json:"cloneAware"`
}

// Probe 读取一个路径的占用事实，不跟随符号链接。实现按平台分文件。
func Probe(path string) (FileUsage, error) { return probe(path) }

// Volume 返回路径所在卷的信息。
func Volume(path string) (VolumeInfo, error) { return volume(path) }

// fill 计算与平台无关的派生字段。
func (u *FileUsage) fill() {
	if u.LogicalBytes > 0 && u.AllocatedBytes < u.LogicalBytes {
		u.SparseRatio = 1 - float64(u.AllocatedBytes)/float64(u.LogicalBytes)
	}
	// 小于一个块的尾部差异不算稀疏；阈值 10% 且至少 1 MiB 空洞。
	u.Sparse = u.SparseRatio >= 0.10 && u.LogicalBytes-u.AllocatedBytes >= 1<<20
}

func (u FileUsage) String() string {
	return fmt.Sprintf("%s logical=%d alloc=%d sparse=%.2f clone=%v/%d private=%d",
		u.Path, u.LogicalBytes, u.AllocatedBytes, u.SparseRatio, u.CloneKnown, u.CloneRefs, u.PrivateBytes)
}
