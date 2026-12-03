package diskanalysis

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/HanoCode/CachePal/internal/core/identity"
)

// ShallowMode 是逐层展开的策略。
type ShallowMode string

const (
	// ModeShallowFull 只遍历当前目录的直接子项，不深入（du -d 1 语义）。
	// 这是完整、准确的，代价是子目录体积需要完整测量才能得到。
	ModeShallowFull ShallowMode = "shallow"
	// ModeQuickShallow 用系统索引估计各子项体积，速度极快，但只覆盖已索引文件。
	ModeQuickShallow ShallowMode = "quick"
)

// ShallowResult 是一次逐层展开的结果。
type ShallowResult struct {
	Root       string      `json:"root"`
	Mode       ShallowMode `json:"mode"`
	ScannedAt  time.Time   `json:"scannedAt"`
	Entries    []EntryInfo `json:"entries"`
	TotalBytes int64       `json:"totalBytes"`
	Coverage   Coverage    `json:"coverage"`
}

// ErrQuickPathUnavailable 已在 quick.go 定义；这里提供带上下文的包装。
func quickUnavailable(err error) error {
	if err == nil {
		return ErrQuickPathUnavailable
	}
	return fmt.Errorf("%w: %v", ErrQuickPathUnavailable, err)
}

// ScanShallow 展开 dir 的直接子项。
//
// 完整模式（ModeShallowFull）复用完整扫描器，结果与 Scan 同口径；
// 快速模式（ModeQuick）走系统索引，失败时返回 ErrQuickPathUnavailable，
// 调用方应显式回退到完整模式 —— 不在这里自动回退，避免界面上的模式选择
// 与实际行为不一致。
func (s *Scanner) ScanShallow(ctx context.Context, dir string, mode ShallowMode) (*ShallowResult, error) {
	dir = filepath.Clean(dir)
	now := s.Now
	if now == nil {
		now = time.Now
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, fmt.Errorf("无法访问分析目标 %s: %w", dir, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("分析目标不是目录: %s", dir)
	}

	switch mode {
	case ModeQuickShallow:
		return s.quickShallow(ctx, dir, now)
	case "", ModeShallowFull:
		return s.fullShallow(ctx, dir, now)
	default:
		return nil, fmt.Errorf("未知的展开模式: %s", mode)
	}
}

// fullShallow 用完整扫描测量每个直接子项。直接子目录用独立的完整扫描，
// 因此耗时与该子树的规模成正比；文件直接取大小。
func (s *Scanner) fullShallow(ctx context.Context, dir string, now func() time.Time) (*ShallowResult, error) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("无法读取目录 %s: %w", dir, err)
	}
	res := &ShallowResult{Root: dir, Mode: ModeShallowFull, ScannedAt: now()}
	for _, ent := range ents {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		p := filepath.Join(dir, ent.Name())
		fi, err := ent.Info()
		if err != nil {
			res.Coverage.ReadErrors++
			continue
		}
		switch {
		case fi.Mode()&os.ModeSymlink != 0:
			res.Coverage.LinkOrMount++
			continue
		case !fi.IsDir() && fi.Mode()&os.ModeType != 0:
			continue
		}
		entry := EntryInfo{
			Name: ent.Name(), Path: p, IsDir: fi.IsDir(),
			ModifiedAt: fi.ModTime().UnixMilli(), Identity: identity.FromInfo(fi),
		}
		if fi.IsDir() {
			sub := &Scanner{Root: p, DirIndex: s.DirIndex, Now: s.Now}
			child, err := sub.Scan(ctx)
			if err != nil {
				// 子目录读不了时只记录缺口，不让整次展开失败。
				res.Coverage.ReadErrors++
				continue
			}
			entry.Bytes, entry.FileCount = child.TotalBytes, child.TotalEntryCount
			res.Coverage.PermissionDenied += child.Coverage.PermissionDenied
			res.Coverage.ReadErrors += child.Coverage.ReadErrors
			res.Coverage.LinkOrMount += child.Coverage.LinkOrMount
		} else {
			entry.Bytes, entry.FileCount = allocatedBytes(fi), 1
		}
		res.TotalBytes += entry.Bytes
		res.Entries = append(res.Entries, entry)
	}
	sortEntries(res.Entries)
	return res, nil
}

// quickShallow 用系统索引估计直接子项体积。
func (s *Scanner) quickShallow(ctx context.Context, dir string, now func() time.Time) (*ShallowResult, error) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("无法读取目录 %s: %w", dir, err)
	}
	children := make([]QuickChild, 0, len(ents))
	for _, ent := range ents {
		p := filepath.Join(dir, ent.Name())
		isDir := ent.IsDir()
		// 符号链接与特殊文件不参与快速展开：
		// - 符号链接判断不了目标是否在范围内，宁可不报；
		// - 特殊文件不占目录空间语义。
		if ent.Type()&os.ModeSymlink != 0 {
			continue
		}
		if !isDir && ent.Type()&os.ModeType != 0 {
			continue
		}
		children = append(children, QuickChild{Path: p, Name: ent.Name(), IsDir: isDir})
	}

	src := spotlightQuickSource(ctx)
	sizes, err := src(dir, children)
	if err != nil {
		return nil, quickUnavailable(err)
	}

	res := &ShallowResult{Root: dir, Mode: ModeQuickShallow, ScannedAt: now(), Coverage: Coverage{QuickPath: true}}
	entries := summarizeQuick(children, sizes, QuickOptions{MaxChildren: VisibleEntryLimit})
	for _, q := range entries {
		res.Entries = append(res.Entries, EntryInfo{
			Name: q.Name, Path: q.Path, Bytes: q.Bytes, FileCount: q.FileCount, IsDir: q.IsDir,
		})
		res.TotalBytes += q.Bytes
	}
	// 索引里查不到的子项记为覆盖缺口：它们存在，但快速路径看不见。
	if unseen := len(children) - len(entries); unseen > 0 {
		res.Coverage.ReadErrors += int64(unseen)
	}
	return res, nil
}

// sortEntries 按字节降序、路径升序排列，保证结果稳定。
func sortEntries(entries []EntryInfo) {
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Bytes != entries[j].Bytes {
			return entries[i].Bytes > entries[j].Bytes
		}
		return entries[i].Path < entries[j].Path
	})
}

// IsQuickUnavailable 报告错误是否表示「快速路径不可用」（调用方应回退完整扫描）。
func IsQuickUnavailable(err error) bool {
	return errors.Is(err, ErrQuickPathUnavailable)
}
