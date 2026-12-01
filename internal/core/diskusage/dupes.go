package diskusage

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"text/tabwriter"
)

// SharedHint 描述一组重复文件之间的块共享关系。
type SharedHint string

const (
	// HintAllClones：组内全部是同一克隆族，删掉任何一个几乎不释放空间。
	HintAllClones SharedHint = "all_clones"
	// HintPartialClones：组内部分成员互为克隆。
	HintPartialClones SharedHint = "partial_clones"
	// HintHardLinked：组内存在同 inode 的硬链接。
	HintHardLinked SharedHint = "hard_linked"
	// HintIndependent：各成员块独立，删除可释放各自的已分配大小。
	HintIndependent SharedHint = "independent"
	// HintUnknown：平台/卷不支持克隆探测（降级口径）。
	HintUnknown SharedHint = "unknown"
)

// Member 是重复组中的一个文件及其单独删除的预计释放量。
type Member struct {
	FileUsage
	// ReclaimIfDeletedAlone 是只删除这一个文件（其余保留）时预计释放的字节数。
	ReclaimIfDeletedAlone int64 `json:"reclaimIfDeletedAlone"`
	// ReclaimExact 为 true 表示来自内核报告（APFS privatesize 或硬链接判定），
	// false 表示按已分配大小估算的上限。
	ReclaimExact bool `json:"reclaimExact"`
}

// Group 是内容相同（sha256 一致）的一组文件。
type Group struct {
	SHA256       string     `json:"sha256"`
	LogicalBytes int64      `json:"logicalBytes"`
	Members      []Member   `json:"members"`
	SharedHint   SharedHint `json:"sharedBlocksHint"`
	// ReclaimKeepOne 是保留第一个成员、删除其余成员的预计释放量。
	ReclaimKeepOne int64  `json:"reclaimKeepOne"`
	Note           string `json:"note,omitempty"`
}

// Report 是 JSON 输出的顶层结构。
type Report struct {
	SchemaVersion int        `json:"schemaVersion"`
	Volume        VolumeInfo `json:"volume"`
	Degraded      bool       `json:"degraded"`
	Groups        []Group    `json:"groups"`
}

// FindDuplicates 以「大小 → sha256」两级分组找出内容相同的普通文件。
// minBytes 以下的文件忽略。paths 由调用方提供（扫描结果或用户选中的目录）。
func FindDuplicates(paths []string, minBytes int64) (map[string][]string, error) {
	bySize := map[int64][]string{}
	for _, p := range paths {
		info, err := os.Lstat(p)
		if err != nil || !info.Mode().IsRegular() || info.Size() < minBytes {
			continue
		}
		bySize[info.Size()] = append(bySize[info.Size()], p)
	}
	out := map[string][]string{}
	for _, ps := range bySize {
		if len(ps) < 2 {
			continue
		}
		for _, p := range ps {
			sum, err := hashFile(p)
			if err != nil {
				continue
			}
			out[sum] = append(out[sum], p)
		}
	}
	for k, v := range out {
		if len(v) < 2 {
			delete(out, k)
		}
	}
	return out, nil
}

// Annotate 为每个重复组探测磁盘占用并给出释放估算。
func Annotate(groups map[string][]string) Report {
	r := Report{SchemaVersion: SchemaVersion}
	var volSet bool
	for sum, paths := range groups {
		sort.Strings(paths)
		g := Group{SHA256: sum}
		for _, p := range paths {
			u, err := Probe(p)
			if err != nil {
				continue
			}
			if !volSet {
				r.Volume, _ = Volume(p)
				volSet = true
			}
			g.LogicalBytes = u.LogicalBytes
			g.Members = append(g.Members, Member{FileUsage: u})
		}
		if len(g.Members) < 2 {
			continue
		}
		estimate(&g)
		if g.SharedHint == HintUnknown {
			r.Degraded = true
		}
		r.Groups = append(r.Groups, g)
	}
	sort.Slice(r.Groups, func(i, j int) bool { return r.Groups[i].ReclaimKeepOne > r.Groups[j].ReclaimKeepOne })
	return r
}

// estimate 计算单个组的共享提示与释放量。规则：
//   - 硬链接（nlink>1）：删除一条路径不释放块，除非它是该 inode 的最后一条；
//   - APFS 克隆信息可得：单独删除释放 PrivateBytes（内核口径）；
//   - 否则：按 AllocatedBytes 估算（上限），标 unknown。
func estimate(g *Group) {
	inodes := map[[2]uint64]int{}
	clones := map[uint64]int{}
	known := true
	for _, m := range g.Members {
		inodes[[2]uint64{m.Dev, m.Inode}]++
		if m.CloneKnown {
			if m.CloneRefs > 1 && m.MayShare {
				clones[m.CloneID]++
			}
		} else {
			known = false
		}
	}
	hardLinked := len(inodes) < len(g.Members)
	for i := range g.Members {
		m := &g.Members[i]
		switch {
		case m.HardLinks > 1:
			m.ReclaimIfDeletedAlone, m.ReclaimExact = 0, true
		case m.CloneKnown:
			m.ReclaimIfDeletedAlone, m.ReclaimExact = m.PrivateBytes, true
		default:
			m.ReclaimIfDeletedAlone = m.AllocatedBytes
		}
	}
	switch {
	case !known:
		g.SharedHint = HintUnknown
		g.Note = "当前平台或卷不支持克隆探测，释放量为已分配大小上限"
	case len(clones) == 1 && sumValues(clones) == len(g.Members):
		g.SharedHint = HintAllClones
		g.Note = "组内文件互为 APFS 克隆，删除副本几乎不释放空间"
	case len(clones) > 0:
		g.SharedHint = HintPartialClones
	case hardLinked:
		g.SharedHint = HintHardLinked
	default:
		g.SharedHint = HintIndependent
	}
	// 保留第一个成员：删除其余成员。同 inode 只计一次；克隆族的块在保留者仍引用时
	// 不释放，所以克隆成员按 PrivateBytes 计（已是内核口径）。
	keep := g.Members[0]
	seen := map[[2]uint64]bool{{keep.Dev, keep.Inode}: true}
	for _, m := range g.Members[1:] {
		key := [2]uint64{m.Dev, m.Inode}
		if seen[key] {
			continue
		}
		seen[key] = true
		if m.HardLinks > 1 {
			continue
		}
		if m.CloneKnown {
			g.ReclaimKeepOne += m.PrivateBytes
		} else {
			g.ReclaimKeepOne += m.AllocatedBytes
		}
	}
}

func sumValues(m map[uint64]int) int {
	n := 0
	for _, v := range m {
		n += v
	}
	return n
}

// WriteJSON 输出带 schemaVersion 的 JSON。
func (r Report) WriteJSON(w io.Writer) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(r)
}

// WriteTable 输出给终端看的表格。
func (r Report) WriteTable(w io.Writer) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintf(tw, "卷: %s  克隆探测: %v  降级: %v\n", r.Volume.FSType, r.Volume.CloneAware, r.Degraded)
	for _, g := range r.Groups {
		fmt.Fprintf(tw, "\n[%s] %s  保留一个可释放≈%s  %s\n", g.SharedHint, g.SHA256[:12], human(g.ReclaimKeepOne), g.Note)
		fmt.Fprintln(tw, "  路径\t逻辑\t已分配\t稀疏\t克隆引用\t单独删除释放")
		for _, m := range g.Members {
			exact := "≈"
			if m.ReclaimExact {
				exact = ""
			}
			fmt.Fprintf(tw, "  %s\t%s\t%s\t%.0f%%\t%d\t%s%s\n", m.Path, human(m.LogicalBytes), human(m.AllocatedBytes),
				m.SparseRatio*100, m.CloneRefs, exact, human(m.ReclaimIfDeletedAlone))
		}
	}
	return tw.Flush()
}

func human(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%dB", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f%c", float64(b)/float64(div), "KMGTPE"[exp])
}

func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return strings.ToLower(hex.EncodeToString(h.Sum(nil))), nil
}
