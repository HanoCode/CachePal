// Package largefiles 实现大文件扫描（系统维护模块）。
//
// 语义对齐参考实现 temp/mangodisk 的 large_files 管线：
//   - 遍历期保留 ≥ CandidateFloorBytes 的候选（用户阈值更低时抬升到下限）；
//   - 结果在内存里按阈值重过滤（Filter），绝不重新遍历磁盘；
//   - 结果排序 size desc, path asc，超上限截断并打 Truncated 标记；
//   - 只读：本包不删除任何东西，删除由服务层经 clean 管线进回收站。
//
// 受保护路径与用户排除项在遍历期跳过并计入 SkippedCount。
package largefiles

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/HanoCode/CachePal/internal/core/identity"
)

// CandidateFloorBytes 是候选保留的硬下限：无论用户阈值多低，遍历期只保留
// 不小于它的文件，避免低阈值扫描把内存撑爆。对齐 mangodisk 的 50 MiB 下限。
const CandidateFloorBytes int64 = 50 << 20

// ResultLimit 是单次返回的条目上限；超出部分留在 Scanner 内可重过滤。
// 变量仅为测试可调（截断路径覆盖），运行时不修改。
var ResultLimit = 2000

// progressInterval 是进度回调的节流间隔。
const progressInterval = 120 * time.Millisecond

// Entry 是一个大文件条目。
type Entry struct {
	Name       string `json:"name"`
	Path       string `json:"path"`
	ParentPath string `json:"parentPath"`
	Size       int64  `json:"size"`
	// Modified 为 RFC3339 UTC 时间字符串。
	Modified string `json:"modified"`
	// Identity 是扫描时捕获的文件身份，服务层删除时复检；不下发前端。
	Identity identity.FileIdentity `json:"-"`
}

// Result 是一次扫描（或重过滤）的结果。TotalCount/TotalBytes 覆盖全部满足
// 阈值的文件，Entries 最多 ResultLimit 条（超出打 Truncated）。
type Result struct {
	Roots         []string `json:"roots"`
	ScannedAt     string   `json:"scannedAt"`
	MinBytes      int64    `json:"minBytes"`
	TotalBytes    int64    `json:"totalBytes"`
	TotalCount    int      `json:"totalCount"`
	ReturnedCount int      `json:"returnedCount"`
	Truncated     bool     `json:"truncated"`
	SkippedCount  int      `json:"skippedCount"`
	Entries       []Entry  `json:"entries"`
}

// Exclusions 是扫描排除项：Paths 为目录前缀（整棵跳过），Names 为精确
// 文件/目录名（任意层级命中即跳过）。
type Exclusions struct {
	Paths []string `json:"paths"`
	Names []string `json:"names"`
	// SameFilesystem 让每个根只扫描同一挂载点；遍历到跨设备子目录时整棵跳过。
	// 默认 false 保持既有行为。
	SameFilesystem bool `json:"sameFilesystem"`
}

// Progress 是遍历进度快照，由服务层节流后转成事件下发。
type Progress struct {
	Stage        string `json:"stage"` // analyzing
	CurrentPath  string `json:"currentPath"`
	ItemsScanned int64  `json:"itemsScanned"`
	BytesScanned int64  `json:"bytesScanned"`
	FoundItems   int64  `json:"foundItems"`
	FoundBytes   int64  `json:"foundBytes"`
	ElapsedMs    int64  `json:"elapsedMs"`
}

// ProtectedCheck 判断路径是否受保护；返回非 nil 表示跳过。
// 服务层注入 safety.Policy.Check，core 不反向依赖具体策略构造。
type ProtectedCheck func(path string) error

// Scanner 是一次可取消的大文件扫描会话（单次使用：Cancel 粘滞，重扫请
// 创建新 Scanner）。retained 保留在会话内，Filter 换阈值时直接内存重过滤。
type Scanner struct {
	mu       sync.Mutex
	retained []Entry
	skipped  int
	roots    []string
	scanned  time.Time
	canceled atomic.Bool
	// initialMinBytes 扫描时使用的初始阈值，用于优化候选集大小。
	initialMinBytes int64
	// candidateFloor 是本次扫描的收入下限（max(硬下限, initialMinBytes)），
	// 在 Scan 入口算好，热循环里只做一次整数比较。
	candidateFloor int64
	// spotlightCancel 让 Cancel() 能中断正在运行的 mdfind 子进程。
	spotlightCancel context.CancelFunc
	// seenFiles 按文件身份（dev+inode）去重：嵌套根被剔除后仍可能经
	// 硬链接/重复路径命中同一文件，只保留第一次出现。
	seenFiles map[identity.FileIdentity]bool
}

// New 创建扫描器。
func New() *Scanner { return &Scanner{} }

// Cancel 取消扫描（粘滞：对已结束的会话再次 Scan 也会立即中止；
// 已保留的候选不受影响）。快速扫描期间同时终止 mdfind 子进程。
func (s *Scanner) Cancel() {
	s.canceled.Store(true)
	s.mu.Lock()
	cancel := s.spotlightCancel
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// Canceled 报告扫描是否被取消。
func (s *Scanner) Canceled() bool { return s.canceled.Load() }

// Scan 遍历 roots，返回满足阈值的大文件结果。遍历期保留 ≥ CandidateFloorBytes
// 的全部候选，结果构建时才按 minBytes 过滤——这样改阈值只需 Filter，不必重扫。
// minBytes 低于下限时抬升到下限。symlink 不跟随；无法读取的路径静默跳过
// （计数），从不致命。ctx 取消或 Cancel() 都会中止遍历，返回已保留的部分。
func (s *Scanner) Scan(ctx context.Context, roots []string, minBytes int64, excl Exclusions, protected ProtectedCheck, onProgress func(Progress)) (Result, error) {
	floor := minBytes
	if floor < CandidateFloorBytes {
		floor = CandidateFloorBytes
	}
	// 遍历期一律保留下限层（CandidateFloorBytes）候选，不随用户阈值收缩：
	// 用户随后调低阈值时，Filter 能在内存里回溯出更多候选，不必重新遍历磁盘。
	s.mu.Lock()
	s.retained = nil
	s.skipped = 0
	s.seenFiles = make(map[identity.FileIdentity]bool)
	// 记录初始阈值，用于结果构建与遥测
	s.initialMinBytes = minBytes
	s.candidateFloor = CandidateFloorBytes
	s.mu.Unlock()

	minBytes = floor
	start := time.Now()
	var scannedItems, scannedBytes, foundItems, foundBytes atomic.Int64
	lastEmit := atomic.Int64{}
	emit := progressEmitter(start, &lastEmit, onProgress, &scannedItems, &scannedBytes, &foundItems, &foundBytes)

	// 热循环内的进度上报上限：emit 每次都会读时钟，逐条目调用是全盘扫描的主要
	// 固定开销之一（实测每条目约 1µs）。这里只按步数计数，真正写进度由
	// emit 内部的 120ms 节流决定，语义不变。
	const emitEvery = 256

	cleanRoots := normalizeRoots(roots)
	for _, root := range cleanRoots {
		if ctx.Err() != nil || s.canceled.Load() {
			break
		}
		rootInfo, err := os.Lstat(root)
		if err != nil {
			s.addSkipped()
			continue
		} else if !rootInfo.IsDir() {
			// 单文件根：直接判断。
			s.consider(root, rootInfo, protected, &foundItems, &foundBytes)
			continue
		}
		rootDev := sameDev(rootInfo)
		// 只有启用跨挂载点限制时才需要目录的 d.Info()（额外一次 syscall）。
		needsDirInfo := excl.SameFilesystem
		// 没有保护策略时不必对每个目录调用它。
		checkDirs := protected != nil
		// 热路径上的不变量提到循环外：避免每条目重复读取字段/长度。
		hasNames := len(excl.Names) > 0
		hasPaths := len(excl.Paths) > 0
		floor := CandidateFloorBytes
		var seen uint64
		_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if ctx.Err() != nil || s.canceled.Load() {
				return filepath.SkipAll
			}
			if err != nil {
				s.addSkipped()
				return nil
			}
			// 进度按步数节流调用，而不是每条目一次。
			if seen%emitEvery == 0 {
				emit(p)
			}
			seen++

			// 目录：只在这些改动命中时才做 d.Info()（额外一次 syscall）。
			// 默认配置下（不做跨挂载点限制）完全跳过；稀疏工程目录
			// （node_modules / venv）因此显著提速。
			if d.IsDir() {
				if needsDirInfo {
					if dirInfo, err := d.Info(); err == nil && sameDev(dirInfo) != rootDev {
						return filepath.SkipDir
					}
				}
				// 用户排除：名称用 DirEntry 自带的 Name，零成本；前缀只对
				// 已配置的路径做字符串比较，不再为每条目拼接 Base。
				if hasNames && nameExcluded(d.Name(), excl) {
					return filepath.SkipDir
				}
				if hasPaths && underAnyPrefix(p, excl.Paths) {
					return filepath.SkipDir
				}
				if checkDirs && protected(p) != nil {
					return filepath.SkipDir
				}
				return nil
			}
			// symlink 不跟随（WalkDir 对 symlink-to-dir 也不会递归，但显式防御）。
			if d.Type()&os.ModeSymlink != 0 {
				return nil
			}
			// 名称排除对文件同样生效。
			if hasNames && nameExcluded(d.Name(), excl) {
				s.addSkipped()
				return nil
			}
			// 只需要大小：WalkDir 拿到的 DirEntry 对普通文件直接返回 cached
			// info，不额外发起 lstat。低于下限的直接返回，不做候选处理。
			info, infoErr := d.Info()
			if infoErr != nil {
				return nil
			}
			scannedItems.Add(1)
			size := info.Size()
			scannedBytes.Add(size)
			if size < floor {
				return nil
			}
			s.consider(p, info, protected, &foundItems, &foundBytes)
			return nil
		})
	}

	return s.finish(cleanRoots, minBytes, ctx.Err())
}

// progressEmitter 生成节流后的进度回调；完整扫描与快速扫描共用，保证事件格式一致。
func progressEmitter(start time.Time, lastEmit *atomic.Int64, onProgress func(Progress), scannedItems, scannedBytes, foundItems, foundBytes *atomic.Int64) func(string) {
	return func(path string) {
		if onProgress == nil {
			return
		}
		now := time.Now().UnixMilli()
		if now-lastEmit.Load() < progressInterval.Milliseconds() {
			return
		}
		lastEmit.Store(now)
		onProgress(Progress{
			Stage:        "analyzing",
			CurrentPath:  path,
			ItemsScanned: scannedItems.Load(),
			BytesScanned: scannedBytes.Load(),
			FoundItems:   foundItems.Load(),
			FoundBytes:   foundBytes.Load(),
			ElapsedMs:    time.Since(start).Milliseconds(),
		})
	}
}

// finish 收口扫描会话：无论成功、取消还是失败，已保留候选都留在会话内，
// 换阈值时仍可内存重过滤（取消前的结果不丢弃）。
func (s *Scanner) finish(cleanRoots []string, minBytes int64, scanErr error) (Result, error) {
	s.mu.Lock()
	s.roots, s.scanned = cleanRoots, time.Now()
	retained := append([]Entry(nil), s.retained...)
	skipped := s.skipped
	s.mu.Unlock()
	res := buildResult(cleanRoots, time.Now().UTC(), minBytes, retained, skipped)
	if scanErr != nil {
		return res, scanErr
	}
	if s.canceled.Load() {
		return res, fmt.Errorf("scan canceled")
	}
	return res, nil
}

// Filter 按新阈值对已保留候选做内存重过滤，不重新遍历磁盘。
// 扫描尚未完成时返回空结果。
func (s *Scanner) Filter(minBytes int64) Result {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.scanned.IsZero() {
		return Result{MinBytes: minBytes}
	}
	if minBytes < CandidateFloorBytes {
		minBytes = CandidateFloorBytes
	}
	return buildResult(s.roots, s.scanned.UTC(), minBytes, append([]Entry(nil), s.retained...), s.skipped)
}

// consider 只按本次扫描的收入下限（max(硬下限, 初始阈值)）收入 retained；
// 受保护路径跳过并计数；同一文件身份（dev+inode）只保留第一次出现。
// 调用方已用 candidateFloor 做过快速筛除，这里再做一次保护。
func (s *Scanner) consider(path string, info os.FileInfo, protected ProtectedCheck, foundItems, foundBytes *atomic.Int64) {
	size := info.Size()
	if size < CandidateFloorBytes {
		return
	}
	if protected != nil {
		if err := protected(path); err != nil {
			s.addSkipped()
			return
		}
	}
	fileID := identity.Capture(path)
	s.mu.Lock()
	if s.seenFiles[fileID] {
		s.mu.Unlock()
		return
	}
	s.seenFiles[fileID] = true
	s.retained = append(s.retained, Entry{
		Name:       filepath.Base(path),
		Path:       path,
		ParentPath: filepath.Dir(path),
		Size:       size,
		Modified:   info.ModTime().UTC().Format(time.RFC3339),
		Identity:   fileID,
	})
	s.mu.Unlock()
	foundItems.Add(1)
	foundBytes.Add(size)
}

func (s *Scanner) addSkipped() {
	s.mu.Lock()
	s.skipped++
	s.mu.Unlock()
}

// skipDir 判断目录是否整棵跳过：用户排除前缀/名称、受保护路径。
func skipDir(p string, excl Exclusions, protected ProtectedCheck) bool {
	if nameExcluded(filepath.Base(p), excl) {
		return true
	}
	for _, pref := range excl.Paths {
		if isUnder(p, pref) {
			return true
		}
	}
	if protected != nil {
		if err := protected(p); err != nil {
			return true
		}
	}
	return false
}

// nameExcluded 报告文件/目录名是否命中名称排除（精确匹配）。
func nameExcluded(base string, excl Exclusions) bool {
	for _, n := range excl.Names {
		if base == n {
			return true
		}
	}
	return false
}

// pathExcluded 判断单个文件是否命中排除前缀或排除名称（快速扫描只用文件路径，
// 没有 WalkDir 的目录剪枝阶段，因此在这里补上前缀判断）。
func pathExcluded(p string, excl Exclusions) bool {
	if nameExcluded(filepath.Base(p), excl) {
		return true
	}
	for _, pref := range excl.Paths {
		if isUnder(p, pref) {
			return true
		}
	}
	return false
}

// normalizeRoots 展开 ~、绝对化、排序去重，并剔除嵌套根（父目录在列表中
// 时子目录不再单独扫描——否则同一文件会被两条根重复计入）。剔除按完整
// 路径比较；大小写归一仅在 Windows 生效。
func normalizeRoots(roots []string) []string {
	out := make([]string, 0, len(roots))
	seen := map[string]bool{}
	for _, r := range roots {
		r = strings.TrimSpace(r)
		if r == "" {
			continue
		}
		if home, err := os.UserHomeDir(); err == nil && strings.HasPrefix(r, "~/") {
			r = filepath.Join(home, r[2:])
		}
		if !filepath.IsAbs(r) {
			if abs, err := filepath.Abs(r); err == nil {
				r = abs
			}
		}
		if runtime.GOOS == "windows" {
			r = strings.ToLower(r)
		}
		if seen[r] {
			continue
		}
		// 嵌套剔除：已入列的根中若包含 r，则 r 是冗余子根，跳过。
		nested := false
		for prev := range seen {
			if prev != r && isUnder(r, prev) {
				nested = true
				break
			}
		}
		if nested {
			continue
		}
		seen[r] = true
		out = append(out, r)
	}
	sort.Strings(out)
	return out
}

// isUnder 报告 path 是否位于 dir 之下（含相等）。
func isUnder(path, dir string) bool {
	if dir == "" {
		return false
	}
	rel, err := filepath.Rel(dir, path)
	if err != nil {
		return false
	}
	return rel == "." || (!strings.HasPrefix(rel, "..") && rel != "")
}

// underAnyPrefix 报告 path 是否位于 prefixes 中任一项之下（含相等）。
// 热路径专用：先用字符串前缀做零分配判断，只有前缀相同时才走 filepath.Rel，
// 避免对遍历到的每一个目录都执行 Rel 计算。
func underAnyPrefix(path string, prefixes []string) bool {
	for _, pref := range prefixes {
		if pref == "" {
			continue
		}
		if path == pref || strings.HasPrefix(path, pref+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// buildResult 按用户阈值过滤，排序、汇总并按上限截断。
func buildResult(roots []string, scannedAt time.Time, minBytes int64, entries []Entry, skipped int) Result {
	filtered := entries[:0:0]
	for _, e := range entries {
		if e.Size >= minBytes {
			filtered = append(filtered, e)
		}
	}
	sort.Slice(filtered, func(i, j int) bool {
		if filtered[i].Size != filtered[j].Size {
			return filtered[i].Size > filtered[j].Size
		}
		return filtered[i].Path < filtered[j].Path
	})
	res := Result{
		Roots:        roots,
		ScannedAt:    scannedAt.Format("2006-01-02 15:04:05"),
		MinBytes:     minBytes,
		TotalCount:   len(filtered),
		Truncated:    len(filtered) > ResultLimit,
		SkippedCount: skipped,
	}
	for _, e := range filtered {
		res.TotalBytes += e.Size
	}
	if len(filtered) > ResultLimit {
		filtered = filtered[:ResultLimit]
	}
	res.Entries = filtered
	res.ReturnedCount = len(filtered)
	return res
}
