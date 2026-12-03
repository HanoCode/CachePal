// Package scan measures what a registry's rules would clean. It produces a
// Plan of Candidates with real measured sizes, filtered by the safety policy,
// for display and user confirmation. Scan never deletes; it only measures.
//
// Measurement walks each rule's paths, expands "~", skips symlinks (per the
// safety policy), and enforces protected paths. Generic cache roots produce a
// single candidate per root when they exceed their MinMB threshold.
package scan

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/HanoCode/CachePal/internal/core/identity"
	"github.com/HanoCode/CachePal/internal/core/rule"
	"github.com/HanoCode/CachePal/internal/core/safety"
)

// Scanner measures cleanup candidates from a registry.
type Scanner struct {
	reg    *rule.Registry
	policy *safety.Policy
	// home is the user's home directory. It is injected (rather than resolved
	// here) so "~" expansion has a single source of truth shared with the
	// safety policy, and so tests can point it at a temp tree.
	home string
	// onProgress, when non-nil, is invoked once per rule as its measurement
	// finishes (name + done/total). It is called from multiple goroutines and
	// must be safe for concurrent use. Errors are never propagated through it.
	onProgress func(Progress)
	// minAgeDays 排除最近 N 天内修改过的顶层条目（0 = 不过滤）。
	// 用于设置里的 keepRecentDays：最近使用过的缓存不推荐清理。
	minAgeDays int
	// minBytes / maxBytes 在候选级别按测量大小筛选（0 = 不限）。
	minBytes int64
	maxBytes int64
	// scope 限定扫描范围（已规范化的绝对路径）；为空表示全盘，不做限制。
	scope []string
	// skipped 在各 Scanner 副本（WithXxx）间共享指针，收集扫描时未能
	// 计入结果的路径；mutex 保护并行规则 worker 的写入。
	skipped *skippedCollector
	// dirIndex 非空时，未变化的规则路径复用上次测量结果，跳过深度遍历。
	// 为空（默认）时行为与引入前完全一致：每次全量。
	dirIndex DirIndex
	// workerLimit 是并行测量规则的并发上限；0 表示使用 maxScanWorkers。
	workerLimit int
}

// maxScanWorkers 是并行测量规则的默认并发上限（bound concurrency for many rules）。
const maxScanWorkers = 8

// DirIndex 是 dirindex.Index 的最小接口，避免 scan 依赖具体实现。
type DirIndex interface {
	Lookup(dir string) (bytes int64, count int, ok bool)
	Put(dir string, bytes int64, count int, scanStarted time.Time)
}

// WithDirIndex returns a copy that consults idx before deep-walking a rule path.
func (s *Scanner) WithDirIndex(idx DirIndex) *Scanner {
	cp := *s
	cp.dirIndex = idx
	return &cp
}

// WithWorkerLimit 限制并行测量规则的并发上限（0 或负数表示沿用默认值 8）。
// 供上层按系统负载下调资源占用；不影响规则之间的结果。
func (s *Scanner) WithWorkerLimit(n int) *Scanner {
	if n <= 0 {
		return s
	}
	if n > maxScanWorkers {
		n = maxScanWorkers
	}
	cp := *s
	cp.workerLimit = n
	return &cp
}

// workerCap 返回实际使用的并发上限。
func (s *Scanner) workerCap() int {
	if s.workerLimit > 0 && s.workerLimit < maxScanWorkers {
		return s.workerLimit
	}
	return maxScanWorkers
}

// WorkerLimitForTest 暴露已设置的并发上限，供接线测试断言；0 表示默认。
func (s *Scanner) WorkerLimitForTest() int { return s.workerLimit }

// measureIndexed 先查目录索引，命中则复用；否则全量遍历并回写。
// 只用于整目录测量（PathModeContents 需逐条 recency 判断，不走缓存）。
// 命中时不会重新收集上次遍历中的 skipped 证据。
// 取消中断的遍历不回写索引：部分计量结果会低估目录体积。
func (s *Scanner) measureIndexed(ctx context.Context, p string) (int64, int) {
	if s.dirIndex == nil {
		return measurePathCtx(ctx, p, s.collect)
	}
	if n, c, ok := s.dirIndex.Lookup(p); ok {
		return n, c
	}
	started := time.Now()
	n, c := measurePathCtx(ctx, p, s.collect)
	if ctx.Err() != nil {
		return n, c
	}
	s.dirIndex.Put(p, n, c, started)
	return n, c
}

// skippedCollector collects scan-side exclusions. Scanner copies share the
// same pointer, so every WithXxx variant writes into one guarded collector.
type skippedCollector struct {
	mu     sync.Mutex
	items  []Skipped
	counts map[string]int
}

// Progress 是扫描过程中的真实统计，数据来自扫描器的文件遍历。
type Progress struct {
	Current      string
	Done         int
	Total        int
	FilesChecked int
	BytesScanned int64
}

// maxSkippedItems caps the evidence list; SkipCounts keeps the FULL totals so
// the UI can still report exact numbers when the list is truncated.
const maxSkippedItems = 200

func newSkippedCollector() *skippedCollector {
	return &skippedCollector{counts: make(map[string]int)}
}

func (c *skippedCollector) add(path, reason string) {
	if c == nil || path == "" || reason == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.counts[reason]++
	if len(c.items) < maxSkippedItems {
		c.items = append(c.items, Skipped{Path: path, Reason: reason})
	}
}

func (c *skippedCollector) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.items = nil
	c.counts = make(map[string]int)
}

func (c *skippedCollector) snapshot() ([]Skipped, map[string]int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	items := append([]Skipped(nil), c.items...)
	counts := make(map[string]int, len(c.counts))
	for k, v := range c.counts {
		counts[k] = v
	}
	return items, counts
}

// collect helpers tolerate a Scanner built without New() (some tests do).
func (s *Scanner) collect(path, reason string) {
	if s.skipped != nil {
		s.skipped.add(path, reason)
	}
}

func (s *Scanner) collectReset() {
	if s.skipped != nil {
		s.skipped.reset()
	}
}

// skipReasonForError maps a filesystem error onto a stable UI category.
// An empty result means "not an anomaly": a rule path that simply does not
// exist (the app was never installed) is a normal scan outcome, not evidence.
func skipReasonForError(err error) string {
	if err == nil {
		return SkipReadErrors
	}
	if os.IsNotExist(err) {
		return ""
	}
	if os.IsPermission(err) || errors.Is(err, fs.ErrPermission) {
		return SkipPermissionDenied
	}
	return SkipReadErrors
}

// New returns a Scanner for reg, guarded by policy, expanding "~" against home.
func New(reg *rule.Registry, policy *safety.Policy, home string) *Scanner {
	return &Scanner{reg: reg, policy: policy, home: home, skipped: newSkippedCollector()}
}

// WithProgress returns a copy of the scanner that reports per-rule progress.
func (s *Scanner) WithProgress(fn func(Progress)) *Scanner {
	cp := *s
	cp.onProgress = fn
	return &cp
}

// WithMinAge returns a copy of the scanner that skips cache entries modified
// within the last n days (0 disables the filter). It backs the keepRecentDays
// setting: recently used caches are not recommended for cleanup.
func (s *Scanner) WithMinAge(days int) *Scanner {
	cp := *s
	cp.minAgeDays = days
	return &cp
}

// WithSizeRange returns a copy limited to candidates whose measured size is
// within [minMB, maxMB]. 0 on either bound disables that bound.
func (s *Scanner) WithSizeRange(minMB, maxMB int) *Scanner {
	cp := *s
	if minMB > 0 {
		cp.minBytes = int64(minMB) << 20
	}
	if maxMB > 0 {
		cp.maxBytes = int64(maxMB) << 20
	}
	return &cp
}

// recentEnough 报告 path 的修改时间是否落在 recent 窗口内（保持现状则 false）。
func recentEnough(path string, days int, now time.Time) bool {
	if days <= 0 {
		return false
	}
	fi, err := os.Stat(path)
	if err != nil {
		return false
	}
	return now.Sub(fi.ModTime()) < time.Duration(days)*24*time.Hour
}

// Scan measures all rules applicable to the current platform and returns a
// Plan sorted by size (largest first). It honours ctx cancellation so a UI can
// abort a long scan. Rules whose paths are protected, or that are below their
// MinMB threshold, are omitted entirely.
func (s *Scanner) Scan(ctx context.Context) (*Plan, error) {
	goos := runtime.GOOS
	home := s.home
	s.collectReset()

	applicable := make([]*rule.Rule, 0, len(s.reg.Rules))
	for i := range s.reg.Rules {
		if s.reg.Rules[i].AppliesToPlatform(goos) {
			applicable = append(applicable, &s.reg.Rules[i])
		}
	}

	// Measure rules in parallel; each rule's measurement is independent.
	// 用计数的 chan 代替 WaitGroup：取消时 Scan 不必等仍在遍历大目录的测量
	// 协程收尾，可以立刻把控制权交还给界面（见下方 select）。
	results := make([]Candidate, len(applicable))
	finished := make(chan struct{}, len(applicable)+len(s.reg.Generic))
	sem := make(chan struct{}, s.workerCap()) // bound concurrency for many rules
	var done atomic.Int64
	var files atomic.Int64
	var bytes atomic.Int64
	// 进度总数 = 适用规则数 + generic 缓存根数，generic 阶段同样回调。
	total := len(applicable) + len(s.reg.Generic)
	// 计数递增与回调在同一把锁内完成，前端收到的 done 严格单调。
	var progMu sync.Mutex
	report := func(name string) {
		if s.onProgress == nil {
			return
		}
		progMu.Lock()
		defer progMu.Unlock()
		s.onProgress(Progress{Current: name, Done: int(done.Add(1)), Total: total, FilesChecked: int(files.Load()), BytesScanned: bytes.Load()})
	}

	for i, r := range applicable {
		go func(idx int, ru *rule.Rule) {
			defer func() { finished <- struct{}{} }()
			sem <- struct{}{}
			defer func() { <-sem }()

			cand, ok := s.measureRule(ctx, ru, home, func(n int, b int64) { files.Add(int64(n)); bytes.Add(b) })
			report(ru.Name)
			if !ok {
				results[idx] = Candidate{} // omitted; filtered below
				return
			}
			results[idx] = cand
		}(i, r)
	}
	// 全部规则测完才继续；但取消后不等测量协程：它们会在下一个检查点自行退出，
	// 结果本来就要被丢弃（调用方按 ctx.Err() 判定取消）。旧实现用 wg.Wait()
	// 阻塞到所有目录遍历结束，这正是「点取消后还要等好几秒」的根因。
	for done := 0; done < len(applicable); {
		select {
		case <-finished:
			done++
		case <-ctx.Done():
			// 取消不是错误：返回已取消的空计划，由调用方按 ctx 判定，
			// 与既有「measureRule 遇到取消返回空候选」的语义保持一致。
			s.collectReset()
			return NewPlan(nil), nil
		}
	}
	if ctx.Err() != nil {
		s.collectReset()
		return NewPlan(nil), nil
	}

	// Collect paths already claimed by a specific rule so a generic cache root
	// does not double-count the same bytes. A generic root (e.g. ~/Library/Caches)
	// may surface a parent dir whose subtree an explicit rule already pointed at
	// (or vice-versa), so the check must be prefix-aware, not exact-match.
	var claimed []string
	for _, c := range results {
		claimed = append(claimed, c.Paths...)
	}

	// Add generic cache roots that exceed their threshold, counting only paths
	// not already covered (ancestor or descendant) by an explicit rule.
	for _, g := range s.reg.Generic {
		if ctx.Err() != nil {
			s.collectReset()
			return NewPlan(nil), nil
		}
		cand, ok := s.measureGeneric(ctx, g, home, claimed, func(n int, b int64) { files.Add(int64(n)); bytes.Add(b) })
		report(filepath.Base(expandHome(g.Root, home)))
		if !ok {
			continue
		}
		results = append(results, cand)
	}

	// Preserve raw measurements before size/recency filters. Hit-rate stats
	// must reflect what the rule actually found, not what the UI chose to show.
	measured := make([]Measured, 0, len(results))
	for _, c := range results {
		if c.RuleID == "" || c.SizeBytes <= 0 {
			continue
		}
		measured = append(measured, Measured{
			RuleID: c.RuleID, Name: c.Name, Bytes: c.SizeBytes, Items: c.ItemCount,
		})
	}

	// Filter out zero-size and cancelled candidates, set default selection.
	var candidates []Candidate
	for _, c := range results {
		if c.RuleID == "" || c.SizeBytes == 0 {
			continue
		}
		if s.minBytes > 0 && c.SizeBytes < s.minBytes {
			continue
		}
		if s.maxBytes > 0 && c.SizeBytes > s.maxBytes {
			continue
		}
		// Derive selection from risk semantics, not a string compare. Only
		// RiskSafe is pre-selected; non-selectable risks are always false.
		// Recent edits additionally turn the default off (never a hard block).
		c.Selected = c.Risk.DefaultSelected() && !c.NeedsReview
		// Newest mtime drives the UI time buckets. Top-level stat only: the
		// per-entry recency decision already happened during measurement.
		days := int64(-1)
		for _, p := range c.Paths {
			fi, err := os.Stat(p)
			if err != nil {
				continue
			}
			d := int64(time.Since(fi.ModTime()).Hours() / 24)
			if d < 0 {
				d = 0
			}
			if days < 0 || d < days {
				days = d
			}
		}
		c.NewestDaysAgo = days
		candidates = append(candidates, c)
	}

	sort.Slice(candidates, func(i, j int) bool {
		return candidates[i].SizeBytes > candidates[j].SizeBytes
	})

	plan := NewPlan(candidates)
	plan.Measured = measured
	if s.skipped != nil {
		items, counts := s.skipped.snapshot()
		plan.Skipped = items
		plan.SkipCounts = counts
	}
	return plan, nil
}

// measureRule expands a rule's paths, applies safety checks, and measures size.
// Returns (Candidate, true) if the rule produced measurable content, or
// (Candidate{}, false) if it should be omitted (protected, missing, cancelled).
func (s *Scanner) measureRule(ctx context.Context, r *rule.Rule, home string, progress func(int, int64)) (Candidate, bool) {
	if ctx.Err() != nil {
		return Candidate{}, false
	}

	var paths []string
	if r.IsDiscovered() {
		// 发现式规则：在搜索根下查找含标记文件的项目，并以其 subdir 作为测量路径。
		roots := make([]string, 0, len(r.DiscoverRoots))
		for _, root := range r.DiscoverRoots {
			roots = append(roots, expandHome(root, home))
		}
		// 用户设置了扫描范围时，直接把搜索根收窄到范围内，避免为了「找项目」
		// 先把整个 home 遍历一遍（取消后也要等它走完）。
		if len(s.scope) > 0 {
			roots = NarrowDiscoverRoots(s.scope, roots, home)
		}
		depth := r.DiscoverDepth
		if depth <= 0 {
			depth = defaultDiscoverDepth
		}
		paths = discoverProjectDirs(ctx, roots, r.DiscoverMarker, r.DiscoverSubdir, depth)
	} else {
		for _, p := range r.Paths {
			expanded := expandHome(p, home)
			matches, err := expandGlob(ctx, expanded)
			if err != nil {
				s.collect(expanded, SkipReadErrors)
				continue
			}
			paths = append(paths, matches...)
		}
	}

	// 扫描范围：固定路径规则只保留位于范围内的路径（发现式结果本身已在范围内）。
	paths = s.filterScope(paths)

	// Safety: reject any path that violates the policy.
	// 记录命中的路径作为 excluded 证据：用户目录红线（如 ~/Downloads）会让
	// 整条规则恒空，此前直接 return 导致 UI 无任何提示，用户以为「没扫到」。
	for _, p := range paths {
		if err := s.policy.Check(p); err != nil {
			s.collect(p, SkipExcluded)
			// A protected path in a rule means the whole rule is unsafe to apply;
			// skip it. This is the hard invariant — even a buggy rule file
			// cannot produce a protected candidate.
			return Candidate{}, false
		}
	}

	// keepRecentDays（minAgeDays）：最近 N 天内修改过的顶层条目不推荐清理，
	// 整条路径都被过滤时该规则不出现在候选中。
	// 规则级 MinAgeDays 优先于全局；0 表示沿用全局。
	minAge := s.minAgeDays
	if r.MinAgeDays > 0 {
		minAge = r.MinAgeDays
	}
	if minAge > 0 {
		now := time.Now()
		var fresh []string
		for _, p := range paths {
			if !recentEnough(p, minAge, now) {
				fresh = append(fresh, p)
			}
		}
		paths = fresh
		if len(paths) == 0 {
			return Candidate{}, false
		}
	}

	var total int64
	var count int
	var needsReview bool
	var executePaths []string
	var ids []identity.FileIdentity
	var pathSizes []PathSize
	for _, p := range paths {
		if ctx.Err() != nil {
			return Candidate{}, false
		}
		var n int64
		var c int
		if r.Mode == rule.PathModeContents {
			measurement := s.measureContentsTree(ctx, p, true, make(map[string]bool))
			n, c = measurement.size, measurement.count
			executePaths = append(executePaths, measurement.targets...)
			ids = append(ids, measurement.identities...)
			needsReview = needsReview || measurement.review
		} else {
			ids = append(ids, identity.Capture(p))
			n, c = s.measureIndexed(ctx, p)
			executePaths = append(executePaths, p)
		}
		total += n
		count += c
		// 只读遥测：逐路径大小供趋势快照做目录级增长追踪。
		if n >= PathSizeMinBytes {
			pathSizes = append(pathSizes, PathSize{Path: p, Bytes: n, Count: c})
		}
		if progress != nil {
			progress(c, n)
		}
	}

	// Honour the MinMB threshold (if set).
	if r.MinMB > 0 && total < int64(r.MinMB)*1024*1024 {
		return Candidate{}, false
	}

	if r.IsCommandBased() {
		// 命令规则的 paths 只用于测量，永远不能进入路径删除管线。
		executePaths = nil
		ids = nil
	}
	return Candidate{
		RuleID:            r.ID,
		Name:              r.Name,
		Risk:              r.Risk,
		Kind:              r.EffectiveKind(),
		Paths:             paths,
		PathMode:          r.Mode,
		ExecutePaths:      executePaths,
		Command:           append([]string(nil), r.Command...),
		SizeBytes:         total,
		ItemCount:         count,
		Regenerable:       r.Regenerable,
		Impact:            r.Impact,
		ImpactWarning:     r.ImpactWarning,
		RebuildCost:       r.RebuildCost,
		RebuildCostNote:   r.RebuildCostNote,
		RequiresNetwork:   r.RequiresNetwork,
		Shared:            r.Shared,
		AffectsLoginState: r.AffectsLoginState,
		PostCleanHint:     r.PostCleanHint,
		NoPathDelete:      r.NoPathDelete,
		Category:          r.EffectiveCategory(),
		Vendor:            r.Vendor,
		HookName:          r.Hook,
		Guide:             r.Guide,
		Identity:          ids,
		NeedsReview:       needsReview,
		PathSizes:         pathSizes,
	}, true
}

// measureGeneric measures all entries directly under a generic cache root.
// Each entry becomes a separate candidate. Entries below MinMB are skipped.
func (s *Scanner) measureGeneric(ctx context.Context, g rule.GenericCacheRoot, home string, claimed []string, progress func(int, int64)) (Candidate, bool) {
	if ctx.Err() != nil {
		return Candidate{}, false
	}

	root := expandHome(g.Root, home)
	if err := s.policy.Check(root); err != nil {
		s.collect(root, SkipExcluded)
		return Candidate{}, false
	}

	entries, err := os.ReadDir(root)
	if err != nil {
		return Candidate{}, false
	}

	var paths []string
	var total int64
	var count int
	var pathSizes []PathSize
	for _, e := range entries {
		if ctx.Err() != nil {
			return Candidate{}, false
		}
		p := filepath.Join(root, e.Name())
		// 通用缓存根的条目只有完全位于扫描范围内才计入。
		if !s.inScope(p) || overlapsAny(p, claimed) {
			continue
		}
		if err := s.policy.Check(p); err != nil {
			continue
		}
		n, c := measurePathCtx(ctx, p, s.collect)
		if n < int64(g.MinMB)*1024*1024 {
			continue
		}
		paths = append(paths, p)
		total += n
		count += c
		if n >= PathSizeMinBytes {
			pathSizes = append(pathSizes, PathSize{Path: p, Bytes: n, Count: c})
		}
		if progress != nil {
			progress(c, n)
		}
	}

	if len(paths) == 0 {
		return Candidate{}, false
	}

	ids := make([]identity.FileIdentity, 0, len(paths))
	for _, p := range paths {
		ids = append(ids, identity.Capture(p))
	}
	return Candidate{
		RuleID:       "generic:" + filepath.Base(root),
		Name:         filepath.Base(root),
		Risk:         g.Risk,
		Kind:         rule.KindDepCache,
		Paths:        paths,
		PathMode:     rule.PathModeWhole,
		ExecutePaths: append([]string(nil), paths...),
		SizeBytes:    total,
		ItemCount:    count,
		Regenerable:  true,
		Impact:       g.Impact,
		Category:     g.Category,
		Identity:     ids,
		PathSizes:    pathSizes,
	}, true
}

// MeasurePath 导出只读测量，供 projects 等上层复用同一套计数口径
// （不跟随符号链接、缺失路径计 0）。
func MeasurePath(path string) (size int64, count int) {
	return measurePath(path)
}

// measurePath walks path and returns its total size in bytes and file/dir count.
// Symlinks are not followed (Lstat). Missing paths contribute zero.
func measurePath(path string) (size int64, count int) {
	return measurePathWithCollector(path, nil)
}

// measurePathWithCollector is measurePath plus real evidence for entries the
// walk could not read. collect may be nil (child measurements / tests).
func measurePathWithCollector(path string, collect func(string, string)) (size int64, count int) {
	return measurePathCtx(context.Background(), path, collect)
}

// measurePathCtx is measurePathWithCollector plus cooperative cancellation:
// the walk aborts as soon as ctx is done (fs.SkipAll), so CancelScan stops
// mid-directory instead of waiting for a 100k+ entry tree to finish.
func measurePathCtx(ctx context.Context, path string, collect func(string, string)) (size int64, count int) {
	record := func(p, reason string) {
		if collect != nil {
			collect(p, reason)
		}
	}
	info, err := os.Lstat(path)
	if err != nil {
		record(path, skipReasonForError(err))
		return 0, 0
	}
	if info.Mode()&os.ModeSymlink != 0 {
		// Don't follow symlinks; measure the link itself (0 bytes typically).
		return 0, 1
	}
	if !info.IsDir() {
		return info.Size(), 1
	}

	// seen 记录已计入的硬链接 inode：同一份数据的多个硬链接只计一次大小与数量，
	// 避免重复计入可回收空间。
	seen := make(map[string]bool)
	_ = filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return fs.SkipAll
		}
		if err != nil {
			record(p, skipReasonForError(err))
			return nil // skip unreadable entries
		}
		if d.Type()&fs.ModeSymlink != 0 {
			count++
			return nil // don't follow
		}
		if d.IsDir() {
			count++
			return nil
		}
		fi, infoErr := d.Info()
		if infoErr == nil {
			if key, ok := hardLinkKey(p, fi); ok {
				if seen[key] {
					return nil // 同一 inode 已计入
				}
				seen[key] = true
			}
			size += fi.Size()
		} else {
			record(p, skipReasonForError(infoErr))
		}
		count++
		return nil
	})
	return size, count
}

// contentsMeasurement 在一次后序遍历中同时完成安全判定、计量与执行目标折叠。
type contentsMeasurement struct {
	size       int64
	count      int
	review     bool
	whole      bool
	targets    []string
	identities []identity.FileIdentity
}

func (s *Scanner) measureContentsSafe(ctx context.Context, dir string) (int64, int, bool, []string) {
	result := s.measureContentsTree(ctx, dir, true, make(map[string]bool))
	return result.size, result.count, result.review, result.targets
}

// 根目录只保留内容；只有整棵子树均允许时才折叠为单个目录执行目标。
func (s *Scanner) measureContentsTree(ctx context.Context, path string, root bool, seen map[string]bool) contentsMeasurement {
	if ctx.Err() != nil {
		return contentsMeasurement{}
	}
	fi, err := os.Lstat(path)
	if err != nil {
		s.collect(path, skipReasonForError(err))
		return contentsMeasurement{}
	}
	result := contentsMeasurement{whole: true}
	if fi.Mode()&os.ModeSymlink != 0 {
		result.count = 1
		result.whole = false
		return result
	}
	if !root {
		if err := s.policy.CheckInfo(path, fi); err != nil {
			s.collect(path, SkipExcluded)
			return contentsMeasurement{}
		}
		verdict, _ := s.policy.Judge(path, fi.ModTime())
		if verdict == safety.VerdictDenied {
			s.collect(path, SkipExcluded)
			return contentsMeasurement{}
		}
		result.review = verdict == safety.VerdictNeedsReview
	}
	if !fi.IsDir() {
		if key, ok := hardLinkKey(path, fi); ok {
			if !seen[key] {
				result.size, result.count = fi.Size(), 1
				seen[key] = true
			}
		} else {
			result.size, result.count = fi.Size(), 1
		}
		result.review = result.review || time.Since(fi.ModTime()) < safety.Recency
		result.targets, result.identities = []string{path}, []identity.FileIdentity{identity.FromInfo(fi)}
		return result
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		s.collect(path, skipReasonForError(err))
		return contentsMeasurement{}
	}
	if !root {
		result.count++
	}
	for _, entry := range entries {
		if ctx.Err() != nil {
			return contentsMeasurement{}
		}
		child := s.measureContentsTree(ctx, filepath.Join(path, entry.Name()), false, seen)
		result.size += child.size
		result.count += child.count
		result.review = result.review || child.review
		result.whole = result.whole && child.whole
		result.targets = append(result.targets, child.targets...)
		result.identities = append(result.identities, child.identities...)
	}
	if !root && result.whole {
		result.targets = []string{path}
		result.identities = []identity.FileIdentity{identity.FromInfo(fi)}
	}
	return result
}

// expandHome replaces a leading "~" with home.
func expandHome(path, home string) string {
	if path == "~" {
		return home
	}
	if len(path) >= 2 && path[0] == '~' && path[1] == '/' {
		return filepath.Join(home, path[2:])
	}
	return path
}

// expandGlob expands a glob pattern; if it has no glob metacharacters, it
// returns the path as-is (existence is checked during measurement).
func expandGlob(ctx context.Context, pattern string) ([]string, error) {
	if !hasGlobMeta(pattern) {
		return []string{pattern}, nil
	}
	if strings.Contains(pattern, "**") {
		return expandRecursiveGlob(ctx, pattern)
	}
	matches, err := filepath.Glob(pattern)
	if err != nil {
		return nil, err
	}
	return matches, nil
}

// expandRecursiveGlob supports a single `**` segment followed by a filename
// pattern, e.g. `~/.codex/sessions/**/*.jsonl`. filepath.Glob has no `**`, so
// walk from the base and match the final component at every depth. Unreadable
// subtrees are skipped rather than aborting the whole scan. The walk honours
// ctx cancellation — a `**` base can cover a huge tree, so without this a
// cancelled scan would keep walking it to the end.
func expandRecursiveGlob(ctx context.Context, pattern string) ([]string, error) {
	idx := strings.Index(pattern, "**")
	base := strings.TrimSuffix(pattern[:idx], string(filepath.Separator))
	rest := strings.TrimPrefix(pattern[idx+2:], string(filepath.Separator))
	if rest == "" {
		return filepath.Glob(base)
	}
	namePat := rest
	if i := strings.LastIndex(rest, string(filepath.Separator)); i >= 0 {
		namePat = rest[i+1:]
	}
	baseMatches, err := filepath.Glob(base)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, b := range baseMatches {
		if ctx.Err() != nil {
			break
		}
		_ = filepath.WalkDir(b, func(p string, d fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return fs.SkipAll
			}
			if err != nil || d.IsDir() {
				return nil
			}
			if ok, _ := filepath.Match(namePat, d.Name()); ok {
				out = append(out, p)
			}
			return nil
		})
	}
	return out, nil
}

// hasGlobMeta reports whether a pattern contains glob metacharacters.
func hasGlobMeta(s string) bool {
	for _, c := range s {
		switch c {
		case '*', '?', '[', ']':
			return true
		}
	}
	return false
}

// overlapsAny reports whether path is the same as, an ancestor of, or a
// descendant of any path in others. Used to prevent double-counting when a
// generic cache root and an explicit rule point at overlapping directories.
func overlapsAny(path string, others []string) bool {
	for _, o := range others {
		if path == o || isAncestor(path, o) || isAncestor(o, path) {
			return true
		}
	}
	return false
}

// isAncestor reports whether ancestor is a parent (at any depth) of path.
func isAncestor(ancestor, path string) bool {
	if ancestor == path {
		return false
	}
	return strings.HasPrefix(path, ancestor+string(filepath.Separator))
}
