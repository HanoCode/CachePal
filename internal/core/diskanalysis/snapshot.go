package diskanalysis

import (
	"sort"
	"time"
)

// DiffMaxDeltas 是对比结果返回的目录差异条数上限，按 |delta| 降序截断。
const DiffMaxDeltas = 500

// Snapshot 是一次扫描的精简快照：目录级聚合列表，供「空间变化」做
// 两两对比。文件级不入快照（体积不可控）；目录数超出 SnapshotDirsLimit
// 时 Truncated=true，对比结果需标注不完整。
type Snapshot struct {
	SchemaVersion   int         `json:"schemaVersion"`
	ID              string      `json:"id"`
	Root            string      `json:"root"`
	ScannedAt       time.Time   `json:"scannedAt"`
	TotalBytes      int64       `json:"totalBytes"`
	TotalEntryCount int64       `json:"totalEntryCount"`
	Truncated       bool        `json:"truncated"`
	Dirs            []DirRecord `json:"dirs"`
}

// SnapshotFromResult 把一次扫描结果压缩为快照。id 由调用方赋值（服务层
// 用 taskID 生成），保证同根路径内唯一。
func SnapshotFromResult(res *Result, id string) *Snapshot {
	dirs := res.Dirs
	if dirs == nil {
		dirs = []DirRecord{}
	}
	return &Snapshot{
		SchemaVersion:   SchemaVersion,
		ID:              id,
		Root:            res.Root,
		ScannedAt:       res.ScannedAt,
		TotalBytes:      res.TotalBytes,
		TotalEntryCount: res.TotalEntryCount,
		Truncated:       res.DirsTruncated,
		Dirs:            dirs,
	}
}

// DirDelta 是一条目录级差异。Added 表示 A 中不存在，Removed 表示 B 中
// 不存在；DeltaBytes = B - A（负为缩小）。
type DirDelta struct {
	Path       string `json:"path"`
	BytesA     int64  `json:"bytesA"`
	BytesB     int64  `json:"bytesB"`
	DeltaBytes int64  `json:"deltaBytes"`
	FilesA     int64  `json:"filesA"`
	FilesB     int64  `json:"filesB"`
	Added      bool   `json:"added"`
	Removed    bool   `json:"removed"`
}

// DiffResult 是两次快照的对比结果。Dirs 按 |DeltaBytes| 降序（并列时按
// 路径），最多 DiffMaxDeltas 条；Truncated 表示任一快照本身不完整。
type DiffResult struct {
	Root            string     `json:"root"`
	ScannedAtA      time.Time  `json:"scannedAtA"`
	ScannedAtB      time.Time  `json:"scannedAtB"`
	TotalBytesA     int64      `json:"totalBytesA"`
	TotalBytesB     int64      `json:"totalBytesB"`
	TotalDeltaBytes int64      `json:"totalDeltaBytes"`
	ChangedCount    int64      `json:"changedCount"`
	AddedCount      int64      `json:"addedCount"`
	RemovedCount    int64      `json:"removedCount"`
	Truncated       bool       `json:"truncated"`
	Dirs            []DirDelta `json:"dirs"`
}

// DiffSnapshots 对比两份快照（a 为基线，b 为当前）。nil、版本不匹配或
// 根路径不同返回 false。根目录记录不参与逐目录对比（整体变化由
// TotalDeltaBytes 表达）；Dirs 未按路径排序时先排序。
func DiffSnapshots(a, b *Snapshot) (*DiffResult, bool) {
	if a == nil || b == nil || a.SchemaVersion != SchemaVersion || b.SchemaVersion != SchemaVersion || a.Root != b.Root {
		return nil, false
	}
	if !sort.SliceIsSorted(a.Dirs, func(i, j int) bool { return a.Dirs[i].Path < a.Dirs[j].Path }) {
		sort.Slice(a.Dirs, func(i, j int) bool { return a.Dirs[i].Path < a.Dirs[j].Path })
	}
	if !sort.SliceIsSorted(b.Dirs, func(i, j int) bool { return b.Dirs[i].Path < b.Dirs[j].Path }) {
		sort.Slice(b.Dirs, func(i, j int) bool { return b.Dirs[i].Path < b.Dirs[j].Path })
	}
	out := &DiffResult{
		Root:        b.Root,
		ScannedAtA:  a.ScannedAt,
		ScannedAtB:  b.ScannedAt,
		TotalBytesA: a.TotalBytes,
		TotalBytesB: b.TotalBytes,
		Truncated:   a.Truncated || b.Truncated,
	}
	out.TotalDeltaBytes = b.TotalBytes - a.TotalBytes

	ai, bi := 0, 0
	deltas := []DirDelta{}
	for ai < len(a.Dirs) || bi < len(b.Dirs) {
		switch {
		case bi >= len(b.Dirs) || (ai < len(a.Dirs) && a.Dirs[ai].Path < b.Dirs[bi].Path):
			// 仅 A 存在：B 中已删除（或被截断）。
			d := a.Dirs[ai]
			ai++
			if d.Path == a.Root {
				continue
			}
			deltas = append(deltas, DirDelta{
				Path: d.Path, BytesA: d.Bytes, FilesA: d.FileCount,
				DeltaBytes: -d.Bytes, Removed: true,
			})
			out.RemovedCount++
		case ai >= len(a.Dirs) || a.Dirs[ai].Path > b.Dirs[bi].Path:
			// 仅 B 存在：新增。
			d := b.Dirs[bi]
			bi++
			if d.Path == b.Root {
				continue
			}
			deltas = append(deltas, DirDelta{
				Path: d.Path, BytesB: d.Bytes, FilesB: d.FileCount,
				DeltaBytes: d.Bytes, Added: true,
			})
			out.AddedCount++
		default:
			x, y := a.Dirs[ai], b.Dirs[bi]
			ai++
			bi++
			if x.Path == a.Root {
				continue
			}
			if x.Bytes == y.Bytes && x.FileCount == y.FileCount {
				continue
			}
			deltas = append(deltas, DirDelta{
				Path: x.Path, BytesA: x.Bytes, BytesB: y.Bytes,
				DeltaBytes: y.Bytes - x.Bytes, FilesA: x.FileCount, FilesB: y.FileCount,
			})
			out.ChangedCount++
		}
	}
	sort.Slice(deltas, func(i, j int) bool {
		ai, bj := abs64(deltas[i].DeltaBytes), abs64(deltas[j].DeltaBytes)
		if ai != bj {
			return ai > bj
		}
		return deltas[i].Path < deltas[j].Path
	})
	if len(deltas) > DiffMaxDeltas {
		deltas = deltas[:DiffMaxDeltas]
	}
	out.Dirs = deltas
	return out, true
}

func abs64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}
