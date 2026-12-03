// Package duplicates 实现重复文件检测（系统维护模块）。
//
// 管线对齐参考实现 temp/mangodisk 的 duplicates 管线，哈希用 sha256（无新增依赖）：
//  1. normalizeRoots：绝对化、排序去重、剔除嵌套在其它根之下的根；
//  2. 遍历 + 按逻辑大小分组，只保留成员数 > 1 的桶；
//  3. 物理别名过滤：同 (dev, ino) 的硬链接只保留一条路径（复用 identity.Capture）；
//  4. 采样哈希（16KiB 头/中/尾三段 + 大小，只用于排除，绝不证明相等）；
//  5. 幸存组全量 sha256（并发 worker，1MiB 缓冲，哈希后复核大小未变）；
//  6. 分组后交给 diskusage.Annotate 做磁盘占用探测与释放估算（硬链接 0、
//     APFS 克隆 PrivateBytes、独立按 AllocatedBytes 上限）。
//
// 受保护路径不跳过而是标记 Policy="protected"（照常报告但不可删除）。
// 本包只读，删除由服务层经 clean 管线进回收站。
package duplicates

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/HanoCode/CachePal/internal/core/diskusage"
	"github.com/HanoCode/CachePal/internal/core/identity"
)

// SampleSegmentBytes 是采样哈希每段的长度（头/中/尾各一段）。
const SampleSegmentBytes = 16 << 10

// MaxHashWorkers 是全量哈希的并发上限（机械盘寻道受限的优化留待后续）。
const MaxHashWorkers = 4

// fullHashBufferBytes 是全量哈希的读取缓冲。
const fullHashBufferBytes = 1 << 20

// progressInterval 是进度回调的节流间隔。
const progressInterval = 120 * time.Millisecond

// 成员删除策略：cleanable 可删；protected 受保护（不可删）。
const (
	PolicyCleanable = "cleanable"
	PolicyProtected = "protected"
)

// Member 是重复组中的一个副本。
type Member struct {
	Path       string `json:"path"`
	Name       string `json:"name"`
	ParentPath string `json:"parentPath"`
	Size       int64  `json:"size"`
	Modified   string `json:"modified"`
	Policy     string `json:"policy"` // cleanable | protected
	// Identity 是扫描时捕获的文件身份，服务层删除时复检；不下发前端。
	Identity identity.FileIdentity `json:"-"`
}

// Group 是内容完全相同（全量 sha256 一致）的一组文件。
type Group struct {
	// ID 是组标识（sha256 前 16 hex），用于前端选择联动。
	ID           string `json:"id"`
	SHA256       string `json:"sha256"`
	BytesPerFile int64  `json:"bytesPerFile"`
	// ReclaimBytes 是保留一份、删除其余成员的预计释放量（diskusage 口径）。
	ReclaimBytes int64    `json:"reclaimBytes"`
	SharedHint   string   `json:"sharedHint"`
	Note         string   `json:"note,omitempty"`
	Members      []Member `json:"members"`
}

// Report 是一次重复扫描的完整结果。Groups 按 ReclaimBytes 降序。
type Report struct {
	Locations    []string `json:"locations"`
	MinBytes     int64    `json:"minBytes"`
	ScannedAt    string   `json:"scannedAt"`
	FilesScanned int64    `json:"filesScanned"`
	SkippedCount int      `json:"skippedCount"`
	// Degraded 表示当前平台/卷不支持克隆探测，释放量为估算上限。
	Degraded     bool    `json:"degraded"`
	TotalReclaim int64   `json:"totalReclaim"`
	Groups       []Group `json:"groups"`
}

// Exclusions 是扫描排除项：Paths 为目录前缀（整棵跳过），Names 为精确
// 文件/目录名。
type Exclusions struct {
	Paths []string `json:"paths"`
	Names []string `json:"names"`
	// SameFilesystem 让每个根只扫描同一挂载点；遍历到跨设备子目录时整棵跳过。
	SameFilesystem bool `json:"sameFilesystem"`
}

// ProtectedCheck 判断路径是否受保护；返回非 nil 表示该成员标记 protected。
type ProtectedCheck func(path string) error

// Progress 是扫描进度快照：analyzing（遍历）→ validating（采样）→ hashing（全量）。
type Progress struct {
	Stage        string `json:"stage"`
	CurrentPath  string `json:"currentPath"`
	FilesScanned int64  `json:"filesScanned"`
	BytesScanned int64  `json:"bytesScanned"`
	HashedFiles  int64  `json:"hashedFiles"`
	ElapsedMs    int64  `json:"elapsedMs"`
}

// Candidate 是遍历期收集的一个候选文件。
type candidate struct {
	path      string
	size      int64
	modTime   time.Time
	protected bool
}

// DuplicateConfig 重复文件扫描配置
type DuplicateConfig struct {
	MinBytes        int64 // 最小文件大小阈值
	MaxHashWorkers  int   // 最大哈希并发数
	UseSamplingOnly bool  // 仅使用采样哈希（快速模式）
	SkipFullHash    bool  // 跳过全量哈希（大文件）
	CacheHashes     bool  // 是否缓存哈希结果
}

// Scanner 是一次可取消的重复扫描会话（单次使用，Cancel 粘滞）。
type Scanner struct {
	canceled atomic.Bool
	cache    *fileHashCache
}

// New 创建扫描器。
func New() *Scanner { return NewWithCache(DefaultHashCache()) }

// NewWithCache 创建带指定缓存的扫描器；cache 为 nil 时禁用缓存。
func NewWithCache(cache *fileHashCache) *Scanner { return &Scanner{cache: cache} }

// Cancel 取消扫描。
func (s *Scanner) Cancel() { s.canceled.Store(true) }

// stop 报告扫描是否应当中止。
func (s *Scanner) stop(ctx context.Context) bool {
	return ctx.Err() != nil || s.canceled.Load()
}

// generateAdaptiveConfig 生成自适应配置
func (s *Scanner) generateAdaptiveConfig(ctx context.Context, roots []string, minBytes int64) DuplicateConfig {
	config := DuplicateConfig{
		MinBytes:        minBytes,
		MaxHashWorkers:  MaxHashWorkers,
		UseSamplingOnly: false,
		SkipFullHash:    false,
		CacheHashes:     s.cache != nil,
	}

	// 基于根目录数量调整配置
	if len(roots) > 3 {
		// 多个根目录，减少深度
		config.UseSamplingOnly = true
	}

	// 大文件阈值调整
	if minBytes > 100*1024*1024 { // 大于100MB
		config.SkipFullHash = true
	}

	// 如果系统负载高，减少worker
	if s.cache != nil && s.cache.systemLoadHigh() {
		config.MaxHashWorkers = max(1, runtime.NumCPU()/4)
		config.UseSamplingOnly = true
	}

	return config
}

// Scan 执行完整管线并返回分组报告。无法读取的文件静默跳过（计数），
// 从不致命；取消时返回错误与未完成的空报告。
func (s *Scanner) Scan(ctx context.Context, roots []string, minBytes int64, excl Exclusions, protected ProtectedCheck, onProgress func(Progress)) (Report, error) {
	return s.ScanWithConfig(ctx, roots, minBytes, excl, protected, onProgress, nil)
}

// ScanWithConfig 使用指定配置执行扫描
func (s *Scanner) ScanWithConfig(ctx context.Context, roots []string, minBytes int64, excl Exclusions, protected ProtectedCheck, onProgress func(Progress), config *DuplicateConfig) (Report, error) {
	start := time.Now()

	// 使用默认配置或传入配置
	var cfg DuplicateConfig
	if config != nil {
		cfg = *config
	} else {
		// 生成自适应配置
		cfg = s.generateAdaptiveConfig(ctx, roots, minBytes)
	}

	// 应用配置
	if cfg.MinBytes > 0 {
		minBytes = cfg.MinBytes
	}

	var progressMu sync.Mutex
	var lastProgress time.Time
	lastStage := ""
	emit := func(stage, path string, files, bytes, hashed int64) {
		if onProgress == nil {
			return
		}
		progressMu.Lock()
		defer progressMu.Unlock()
		if stage == lastStage && time.Since(lastProgress) < progressInterval {
			return
		}
		lastStage, lastProgress = stage, time.Now()
		onProgress(Progress{
			Stage:        stage,
			CurrentPath:  path,
			FilesScanned: files,
			BytesScanned: bytes,
			HashedFiles:  hashed,
			ElapsedMs:    time.Since(start).Milliseconds(),
		})
	}

	var filesScanned, bytesScanned, skipped atomic.Int64
	step := func(stage, path string) {
		emit(stage, path, filesScanned.Load(), bytesScanned.Load(), 0)
	}

	// 使用配置中的worker数量
	workers := cfg.MaxHashWorkers
	if workers <= 0 {
		workers = min(MaxHashWorkers, max(1, runtime.NumCPU()))
	}

	locations := normalizeRoots(roots)

	// 阶段 1：遍历 + 按大小分组。
	bySize := map[int64][]candidate{}
	for _, root := range locations {
		if s.stop(ctx) {
			break
		}
		rootInfo, err := os.Lstat(root)
		if err != nil || !rootInfo.IsDir() {
			skipped.Add(1)
			continue
		}
		rootDev := sameDev(rootInfo)
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if s.stop(ctx) {
				return fs.SkipAll
			}
			if err != nil {
				skipped.Add(1)
				return nil
			}
			if d.IsDir() {
				if excl.SameFilesystem && p != root {
					if dirInfo, err := d.Info(); err == nil && sameDev(dirInfo) != rootDev {
						return fs.SkipDir
					}
				}
				if nameExcluded(filepath.Base(p), excl) || pathExcluded(p, excl) {
					return fs.SkipDir
				}
				step("analyzing", p)
				return nil
			}
			if d.Type()&fs.ModeSymlink != 0 {
				return nil
			}
			if nameExcluded(filepath.Base(p), excl) {
				skipped.Add(1)
				return nil
			}
			info, err := d.Info()
			if err != nil {
				skipped.Add(1)
				return nil
			}
			filesScanned.Add(1)
			bytesScanned.Add(info.Size())
			step("analyzing", p)
			if !info.Mode().IsRegular() || info.Size() < minBytes {
				return nil
			}
			prot := false
			if protected != nil {
				if err := protected(p); err != nil {
					prot = true // 受保护：照常参与分组，只是不可删。
				}
			}
			bySize[info.Size()] = append(bySize[info.Size()], candidate{path: p, size: info.Size(), modTime: info.ModTime(), protected: prot})
			return nil
		})
	}
	if err := s.stopped(ctx); err != nil {
		return Report{}, err
	}

	// 阶段 2：保留 >1 成员的桶，物理别名（硬链接）去重。
	var buckets [][]candidate
	for _, cands := range bySize {
		if len(cands) < 2 {
			continue
		}
		sort.Slice(cands, func(i, j int) bool { return cands[i].path < cands[j].path })
		if cands = dedupeAliases(cands); len(cands) > 1 {
			buckets = append(buckets, cands)
		}
	}
	sort.Slice(buckets, func(i, j int) bool { return buckets[i][0].size > buckets[j][0].size })

	// 阶段 3：采样哈希（只用于排除不同内容）。
	type sampleGroup struct {
		size  int64
		hash  string
		cands []candidate
	}
	var sampleGroups []sampleGroup
	for _, bucket := range buckets {
		if s.stop(ctx) {
			break
		}
		// worker 只写各自结果槽，归并与回调节流保持有界且无共享映射竞争。
		hashes := make([]string, len(bucket))
		jobs := make(chan int)
		var sampleWorkers sync.WaitGroup
		for i := 0; i < workers; i++ {
			sampleWorkers.Add(1)
			go func() {
				defer sampleWorkers.Done()
				for i := range jobs {
					if s.stop(ctx) {
						continue
					}
					c := bucket[i]
					h, err := sampleHash(c.path, c.size)
					if err != nil {
						skipped.Add(1)
						continue
					}
					hashes[i] = h
					step("validating", c.path)
				}
			}()
		}
		for i := range bucket {
			if s.stop(ctx) {
				break
			}
			jobs <- i
		}
		close(jobs)
		sampleWorkers.Wait()
		bySample := map[string][]candidate{}
		for i, h := range hashes {
			if h != "" {
				bySample[h] = append(bySample[h], bucket[i])
			}
		}
		for h, cands := range bySample {
			if len(cands) > 1 {
				sampleGroups = append(sampleGroups, sampleGroup{size: bucket[0].size, hash: h, cands: cands})
			}
		}
	}
	if err := s.stopped(ctx); err != nil {
		return Report{}, err
	}
	// 全量哈希按候选字节数降序（大文件优先出结果，用户可提前下钻）。
	sort.Slice(sampleGroups, func(i, j int) bool {
		return totalBytes(sampleGroups[i].cands) > totalBytes(sampleGroups[j].cands)
	})

	// 阶段 4：全量哈希（并发 worker）。
	type fullResult struct {
		size  int64
		hash  string
		cands []candidate
	}
	hashedFiles := atomic.Int64{}
	fullCount := 0
	for _, g := range sampleGroups {
		fullCount += len(g.cands)
	}
	results := make(chan fullResult, fullCount)

	jobs := make(chan sampleGroup)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for g := range jobs {
				if s.stop(ctx) {
					continue
				}
				hashes := make([]string, len(g.cands))
				ok := true
				for j, c := range g.cands {
					h, cached := "", false
					if s.cache != nil {
						h, cached = s.cache.Lookup(c.path, c.size, c.modTime)
					}
					if !cached {
						var err error
						h, err = fullHash(c.path)
						if err != nil {
							ok = false
							break
						}
						if s.cache != nil {
							s.cache.Put(c.path, c.size, c.modTime, h)
						}
					}
					hashedFiles.Add(1)
					emit("hashing", c.path, filesScanned.Load(), bytesScanned.Load(), hashedFiles.Load())
					// 哈希期间文件被改写则丢弃该成员（宁可漏报不可错报）。
					if info, e := os.Lstat(c.path); e != nil || info.Size() != c.size || info.ModTime() != c.modTime {
						ok = false
						break
					}
					hashes[j] = h
				}
				if !ok {
					continue
				}
				for i, c := range g.cands {
					results <- fullResult{size: g.size, hash: hashes[i], cands: []candidate{c}}
				}
			}
		}()
	}
	for _, g := range sampleGroups {
		jobs <- g
	}
	close(jobs)
	wg.Wait()
	close(results)
	if err := s.stopped(ctx); err != nil {
		return Report{}, err
	}
	// 缓存写失败只影响下次命中率，不作为扫描失败。
	_ = s.cache.Flush()

	// 阶段 5：按全量哈希分组，交 diskusage.Annotate 探测释放量。
	byHash := map[string][]candidate{}
	for r := range results {
		byHash[r.hash] = append(byHash[r.hash], r.cands...)
	}
	groups := map[string][]string{}
	meta := map[string]candidate{}
	for h, cands := range byHash {
		if len(cands) < 2 {
			continue
		}
		seen := map[string]bool{}
		paths := make([]string, 0, len(cands))
		for _, c := range cands {
			if seen[c.path] {
				continue
			}
			seen[c.path] = true
			paths = append(paths, c.path)
			meta[c.path] = c
		}
		if len(paths) > 1 {
			groups[h] = paths
		}
	}
	report := Report{
		Locations:    locations,
		MinBytes:     minBytes,
		ScannedAt:    time.Now().Format("2006-01-02 15:04:05"),
		FilesScanned: filesScanned.Load(),
		SkippedCount: int(skipped.Load()),
	}
	annotated := diskusage.Annotate(groups)
	report.Degraded = annotated.Degraded
	for _, g := range annotated.Groups {
		members := make([]Member, 0, len(g.Members))
		for _, m := range g.Members {
			c, ok := meta[m.Path]
			policy := PolicyCleanable
			var mod time.Time
			if ok {
				if c.protected {
					policy = PolicyProtected
				}
				mod = c.modTime
			}
			members = append(members, Member{
				Path:       m.Path,
				Name:       filepath.Base(m.Path),
				ParentPath: filepath.Dir(m.Path),
				Size:       m.LogicalBytes,
				Modified:   mod.UTC().Format(time.RFC3339),
				Policy:     policy,
				Identity:   identity.Capture(m.Path),
			})
		}
		report.Groups = append(report.Groups, Group{
			ID:           g.SHA256[:16],
			SHA256:       g.SHA256,
			BytesPerFile: g.LogicalBytes,
			ReclaimBytes: g.ReclaimKeepOne,
			SharedHint:   string(g.SharedHint),
			Note:         g.Note,
			Members:      members,
		})
		report.TotalReclaim += g.ReclaimKeepOne
	}
	// Annotate 已按 ReclaimKeepOne 降序；同释放量按 hash 稳定排序。
	sort.SliceStable(report.Groups, func(i, j int) bool {
		if report.Groups[i].ReclaimBytes != report.Groups[j].ReclaimBytes {
			return report.Groups[i].ReclaimBytes > report.Groups[j].ReclaimBytes
		}
		return report.Groups[i].SHA256 < report.Groups[j].SHA256
	})
	return report, nil
}

// stopped 统一判断取消/超时，返回会话错误。
func (s *Scanner) stopped(ctx context.Context) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if s.canceled.Load() {
		return fmt.Errorf("scan canceled")
	}
	return nil
}

// ValidateDeletion 服务端强制删除不变式：路径必须在报告内、必须 cleanable、
// 当前大小未变，且每组至少保留一个副本。任一违反整批拒绝（fail-closed）。
// 返回去重后的有效路径列表。
func (r Report) ValidateDeletion(selected []string) ([]string, error) {
	index := map[string]int{} // path -> group 下标
	for gi, g := range r.Groups {
		for _, m := range g.Members {
			index[m.Path] = gi
		}
	}
	seen := map[string]bool{}
	picked := map[int]int{} // group 下标 -> 选中数
	valid := make([]string, 0, len(selected))
	for _, p := range selected {
		if seen[p] {
			continue
		}
		seen[p] = true
		gi, ok := index[p]
		if !ok {
			return nil, fmt.Errorf("路径不在本次扫描结果中：%s", p)
		}
		member := memberAt(r.Groups[gi], p)
		if member == nil {
			return nil, fmt.Errorf("路径不在本次扫描结果中：%s", p)
		}
		if member.Policy == PolicyProtected {
			return nil, fmt.Errorf("受保护的文件不可删除：%s", p)
		}
		if info, err := os.Lstat(p); err != nil || info.Size() != member.Size {
			return nil, fmt.Errorf("文件已变化，请重新扫描：%s", p)
		}
		picked[gi]++
		valid = append(valid, p)
	}
	for gi, n := range picked {
		g := r.Groups[gi]
		cleanable := 0
		for _, m := range g.Members {
			if m.Policy == PolicyCleanable {
				cleanable++
			}
		}
		if cleanable-n < 1 {
			return nil, fmt.Errorf("每组至少保留一个副本：%s", g.Members[0].Path)
		}
	}
	return valid, nil
}

func memberAt(g Group, path string) *Member {
	for i := range g.Members {
		if g.Members[i].Path == path {
			return &g.Members[i]
		}
	}
	return nil
}

// dedupeAliases 按 (dev, ino) 去重硬链接；身份不可证（Windows 无 inode 时）
// 保留全部，交由释放估算兜底（硬链接删除释放 0）。
func dedupeAliases(cands []candidate) []candidate {
	out := cands[:0:0]
	seen := map[[2]uint64]bool{}
	for _, c := range cands {
		id := identity.Capture(c.path)
		if !id.HasInode {
			out = append(out, c)
			continue
		}
		key := [2]uint64{id.Dev, id.Inode}
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, c)
	}
	return out
}

// sampleHash 只用于排除：大小（小端 8 字节）+ 头/中/尾 16KiB 三段。
func sampleHash(path string, size int64) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	var sizeBuf [8]byte
	binary.LittleEndian.PutUint64(sizeBuf[:], uint64(size))
	if _, err := h.Write(sizeBuf[:]); err != nil {
		return "", err
	}
	seg := make([]byte, SampleSegmentBytes)
	offsets := sampleOffsets(size)
	for _, off := range offsets {
		if _, err := f.Seek(off, io.SeekStart); err != nil {
			return "", err
		}
		n, err := io.ReadFull(f, seg)
		if err != nil && err != io.ErrUnexpectedEOF {
			return "", err
		}
		if _, err := h.Write(seg[:n]); err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// sampleOffsets 返回头/中/尾三段偏移；小文件去重避免重复读同一段。
func sampleOffsets(size int64) []int64 {
	if size <= SampleSegmentBytes {
		return []int64{0}
	}
	if size <= 2*SampleSegmentBytes {
		return []int64{0, size - SampleSegmentBytes}
	}
	return []int64{0, size/2 - SampleSegmentBytes/2, size - SampleSegmentBytes}
}

// fullHash 全量 sha256，1MiB 缓冲。
func fullHash(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	buf := make([]byte, fullHashBufferBytes)
	for {
		n, err := f.Read(buf)
		if n > 0 {
			if _, werr := h.Write(buf[:n]); werr != nil {
				return "", werr
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// normalizeRoots 展开 ~、绝对化、排序去重，并剔除嵌套在其它根之下的根。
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
		seen[r] = true
		out = append(out, r)
	}
	sort.Strings(out)
	// 嵌套剔除：若某根位于已保留根之下则丢弃（避免重复计数）。
	kept := make([]string, 0, len(out))
	for _, r := range out {
		nested := false
		for _, k := range kept {
			if isUnder(r, k) {
				nested = true
				break
			}
		}
		if !nested {
			kept = append(kept, r)
		}
	}
	return kept
}

// pathExcluded 报告路径是否落在排除前缀之下。
func pathExcluded(path string, excl Exclusions) bool {
	for _, pref := range excl.Paths {
		if isUnder(path, pref) {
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

func totalBytes(cands []candidate) int64 {
	var n int64
	for _, c := range cands {
		n += c.size
	}
	return n
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
