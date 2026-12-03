// Package diskanalysis 的「快速路径」：利用系统索引做逐层展开。
//
// 完整扫描（scan.go）遍历整棵子树才能得到一个目录的体积。而磁盘分析页的
// 交互是逐层下钻的：用户点开一个目录，只需知道它的直接子项各占多少。
// 这时不必下钻到底 —— 直接查系统索引就能得到子目录的体积。
//
// ⚠ 实机验证结论（2026-12-03，macOS / Apple Silicon / APFS）：
// 在一个约 3.5 万个文件的真实仓库上直接对比后，快速路径**并不总是更快**，
// 也不够准确：
//
//		目录                                    mdfind 快速    完整扫描   mdfind/完整
//		~/code/github/CachePal（3.5 万文件）      2.4 s         0.16 s    33~100%（见下）
//		dir/bin                                 48.6 MB       62.3 MB    78%
//		dir/cmd                                295 B         4 KB       7%（几乎未索引）
//		dir/temp                                 549 MB       1919 MB    29%
//
//	  - 时间：瓶颈不在满载查询本身（约 1 s），而在 mdfind 每返回一条路径就要
//	    取属性；完整遍历在同一目录上只要 0.16 s。原因是完整扫描已把并发
//	    worker 池铺满，而 mdfind 是单进程串行输出，它的优势只在「条目数极大
//	    且完整遍历会因为目录嵌套而变慢」时才显现，本地 SSD 上并不能稳定成立。
//	  - 准确性：只覆盖已索引文件，实测只能拿到 7%~100%，会明显低估体积。
//	  - 口径：索引里的 kMDItemFSSize 是逻辑大小，而完整扫描用 st_blocks
//	    分配大小，两者本来就不是同一个量，混用会让用户看到不一致的数字。
//
// 因此本包把它保持为**显式选择**的路径（前端默认不勾选、结果打 quickPath
// 标记并在界面上如实提示），绝不默认启用，也不拿它替代完整扫描。
//
// 语义边界（必须写在调用点上，不能藏）：
//   - 快速路径只覆盖「已索引」（Spotlight 收录）的文件，未索引的位置体积偏小；
//   - 因此结果的 Coverage 会标记 QuickPath=true，UI 需要提示「快速结果，可能不完整」；
//   - 任何失败都不得伪装成成功：未索引/命令不可用时返回 ErrQuickPathUnavailable，
//     调用方据此回退到完整遍历（与 largefiles 的 Spotlight 实现同款约定）。
package diskanalysis

import (
	"errors"
	"sort"
)

// ErrQuickPathUnavailable 表示当前环境不能使用快速路径，调用方应回退完整扫描。
var ErrQuickPathUnavailable = errors.New("快速路径不可用")

// QuickChild 是一个待查询的直接子项。
type QuickChild struct {
	Path  string
	Name  string
	IsDir bool
}

// QuickSizes 是一个子项的索引体积；Indexed=false 表示索引里没有任何记录。
type QuickSizes struct {
	Bytes   int64
	Count   int64
	Indexed bool
}

// QuickEntry 是快速路径返回的一条直接子项。
type QuickEntry struct {
	Name      string
	Path      string
	Bytes     int64
	IsDir     bool
	FileCount int64
}

// QuickSource 由平台实现提供：给定目录与其直接子项，返回各子项的体积。
// 返回值与 children 等长、下标一一对应；无法确定的项应返回 Indexed=false。
type QuickSource func(dir string, children []QuickChild) ([]QuickSizes, error)

// QuickOptions 控制快速路径的行为。
type QuickOptions struct {
	// MaxChildren 是单次展开最多返回的直接子项数（按体积降序截断）。
	MaxChildren int
}

// summarizeQuick 把逐子项的索引结果折算成有界、可展示的直接子项列表。
// 该函数是纯函数：平台快速源与测试共用同一口径，保证跨平台行为一致。
func summarizeQuick(children []QuickChild, sizes []QuickSizes, opts QuickOptions) []QuickEntry {
	limit := opts.MaxChildren
	if limit <= 0 {
		limit = VisibleEntryLimit
	}
	out := make([]QuickEntry, 0, len(children))
	for i, c := range children {
		if i >= len(sizes) {
			break
		}
		s := sizes[i]
		// 索引里没有记录的子项不参与结果：体积未知不等于 0 字节，
		// 列出来会误导用户（与「跳过一律计数、绝不静默丢弃」的 Coverage 约定一致）。
		if !s.Indexed {
			continue
		}
		out = append(out, QuickEntry{
			Name:      c.Name,
			Path:      c.Path,
			Bytes:     s.Bytes,
			IsDir:     c.IsDir,
			FileCount: s.Count,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Bytes != out[j].Bytes {
			return out[i].Bytes > out[j].Bytes
		}
		return out[i].Path < out[j].Path
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}
