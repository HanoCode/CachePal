// Package diskanalysis 实现「磁盘空间分析」：只读目录树扫描（du 语义）、
// 有界结果投影、会话内余量分页、快照持久化与两两对比。
//
// 遍历与投影模型对齐 temp/mangodisk（只读参考仓库）：跳过一律计数进
// Coverage（绝不静默丢弃）、进度跨边界只传稳定字段不传文案、结果有界
// （可见条目 + 层级树 + 余量分页）。硬链接按 (dev,ino) 全局去重只计一次；
// 符号链接不跟随；跨挂载点（st_dev 不同）不深入。
//
// 并发模型：固定 worker 池消费目录任务队列；每个目录任务记录未折叠的
// 子目录数（pending），子任务完成后折叠进父聚合并递减计数，归零且自身
// 已处理完即向上完成——与 mangodisk 的 pending-directory 树同构。
// goroutine 数恒等于 worker 数，与目录规模无关。
package diskanalysis

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/HanoCode/CachePal/internal/core/identity"
)

// SchemaVersion 是结果与快照的持久化格式版本；不匹配时整体作废。
const SchemaVersion = 1

const (
	// progressInterval 是进度回调的最小间隔；结束状态不受节流约束。
	progressInterval = 100 * time.Millisecond

	// VisibleEntryLimit 是结果 DTO 中根目录可见条目数上限，其余走余量分页。
	VisibleEntryLimit = 500

	// RemainderPageSize 是余量分页的默认页大小。
	RemainderPageSize = 200

	// 层级树（图表投影）的有界参数，对齐 mangodisk hierarchy.rs。
	HierarchyMaxDepth    = 6
	HierarchyMaxChildren = 64
	HierarchyMaxNodes    = 2048

	// SnapshotDirsLimit 是单次快照记录的目录聚合上限；超限截断并在
	// 快照上标记 Truncated（diff 结果标注不完整）。
	SnapshotDirsLimit = 200000
)

// Progress 是一次进度快照；文案由前端本地化，这里只传稳定字段。
type Progress struct {
	CurrentPath  string `json:"currentPath"`
	FilesChecked int64  `json:"filesChecked"`
	BytesScanned int64  `json:"bytesScanned"`
	ElapsedMs    int64  `json:"elapsedMs"`
	Finished     bool   `json:"finished"`
}

// Coverage 记录扫描未能覆盖的部分。任何跳过都必须计数，不允许静默丢弃。
type Coverage struct {
	PermissionDenied int64 `json:"permissionDenied"`
	ReadErrors       int64 `json:"readErrors"`
	LinkOrMount      int64 `json:"linkOrMount"`
	// QuickPath 为 true 表示结果来自系统索引的快速路径：只包含已索引文件，
	// 未索引位置会被低估。UI 必须据此提示，不得把快速结果当成完整结果。
	QuickPath bool `json:"quickPath"`
}

// Total 是三类跳过的合计，对应结果里的 skippedCount。
func (c Coverage) Total() int64 {
	return c.PermissionDenied + c.ReadErrors + c.LinkOrMount
}

// EntryInfo 是当前目录下一条可见条目（文件或目录）。
type EntryInfo struct {
	Name       string                `json:"name"`
	Path       string                `json:"path"`
	Bytes      int64                 `json:"bytes"`
	FileCount  int64                 `json:"fileCount"`
	IsDir      bool                  `json:"isDir"`
	Identity   identity.FileIdentity `json:"-"`
	ModifiedAt int64                 `json:"modifiedAt"` // unix 毫秒
}

// DirNode 是图表用的层级树节点（有界投影）。
type DirNode struct {
	Name      string     `json:"name"`
	Path      string     `json:"path"`
	Bytes     int64      `json:"bytes"`
	FileCount int64      `json:"fileCount"`
	Children  []*DirNode `json:"children"`
}

// DirRecord 是快照用的一条目录聚合（仅目录，文件级不入快照）。
type DirRecord struct {
	Identity  identity.FileIdentity `json:"-"`
	Path      string                `json:"path"`
	Bytes     int64                 `json:"bytes"`
	FileCount int64                 `json:"fileCount"`
}

// Result 是一次扫描的完整结果。Entries 是根目录直接子条目的完整列表
// （DTO 投影时截断为 VisibleEntryLimit，其余走余量分页）；Hierarchy 是
// 有界层级树；Dirs 是全部目录聚合（供快照持久化，按路径排序，超出
// SnapshotDirsLimit 时截断并标记 Truncated）。大小全部由后端计算，
// 前端只渲染不做文件系统调用。
type Result struct {
	SchemaVersion   int         `json:"schemaVersion"`
	ScanID          string      `json:"scanId"`
	Root            string      `json:"root"`
	ScannedAt       time.Time   `json:"scannedAt"`
	TotalBytes      int64       `json:"totalBytes"`
	TotalEntryCount int64       `json:"totalEntryCount"`
	SkippedCount    int64       `json:"skippedCount"`
	Coverage        Coverage    `json:"coverage"`
	Entries         []EntryInfo `json:"entries"`
	Hierarchy       *DirNode    `json:"directoryHierarchy"`
	Dirs            []DirRecord `json:"-"`
	DirsTruncated   bool        `json:"-"`
}

// DirIndex 是目录缓存的最小接口，与 internal/core/scan 的 DirIndex 同形；
// dirindex.Index 直接满足。可为 nil（全量遍历）。
type DirIndex interface {
	Lookup(dir string) (bytes int64, count int, ok bool)
	Put(dir string, bytes int64, count int, scanStarted time.Time)
}

// Scanner 是只读目录树扫描器。
type Scanner struct {
	Root     string
	DirIndex DirIndex
	// Progress 在扫描期间被并发调用；本扫描器保证最多每 progressInterval
	// 一次，结束状态必发。
	Progress func(Progress)
	// Now 用于测试注入；nil 时用 time.Now。
	Now func() time.Time
}

// dirState 是一个目录的聚合。字段全部在 mu 内读写（worker 折叠会并发写父聚合）。
type dirState struct {
	identity  identity.FileIdentity
	bytes     int64
	files     int64
	modTime   int64 // unix 毫秒
	dirtyRead bool  // 子树内存在读取失败或被取消，聚合不完整，不回填缓存
	cached    bool  // dirindex 命中，未实际遍历
}

// dirTask 是 worker 队列里的一个目录任务。
type dirTask struct {
	path      string
	parent    *dirTask
	isRoot    bool
	st        dirState
	processed bool       // 本目录条目循环已结束
	pending   int        // 尚未折叠完成的子任务数
	dirKids   []*dirTask // 直接子目录任务（折叠完成后释放，仅根目录保留引用）
}

type scanRun struct {
	s       *Scanner
	ctx     context.Context
	root    string
	rootDev uint64
	start   time.Time

	mu      sync.Mutex
	cond    *sync.Cond
	queue   []*dirTask
	stopped bool
	idle    int
	workers sync.WaitGroup

	done     chan struct{}
	doneOnce sync.Once
	fail     error

	filesChecked atomic.Int64
	bytesScanned atomic.Int64
	coverage     Coverage // mu 内更新
	skipped      atomic.Int64
	visitedDirs  atomic.Int64

	currentPath atomic.Value // string
	lastEmitMs  atomic.Int64

	dirstate map[string]*dirState
	children map[string][]string // 仅目录子路径，供层级树构建
	links    map[linkKey]struct{}
	rootEnts []EntryInfo

	dirstateTruncated bool // 目录数超出 SnapshotDirsLimit
}

type linkKey struct {
	dev uint64
	ino uint64
}

// Scan 执行扫描。返回的 Result.ScanID 为空，由调用方（服务层）赋值。
func (s *Scanner) Scan(ctx context.Context) (*Result, error) {
	now := s.Now
	if now == nil {
		now = time.Now
	}
	root := s.Root
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	root = filepath.Clean(root)
	info, err := os.Lstat(root)
	if err != nil {
		return nil, fmt.Errorf("无法访问分析目标 %s: %w", root, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("分析目标不是目录: %s", root)
	}

	run := &scanRun{
		s:        s,
		ctx:      ctx,
		root:     root,
		rootDev:  devOf(info),
		start:    now(),
		done:     make(chan struct{}),
		dirstate: map[string]*dirState{},
		children: map[string][]string{},
		links:    map[linkKey]struct{}{},
	}
	run.cond = sync.NewCond(&run.mu)
	run.currentPath.Store(root)

	// 取消观察者：置停队列并唤醒所有 worker，关闭 done 让 Scan 返回。
	go func() {
		<-ctx.Done()
		run.mu.Lock()
		run.fail = ctx.Err()
		run.stopped = true
		run.cond.Broadcast()
		run.mu.Unlock()
		run.doneOnce.Do(func() { close(run.done) })
	}()

	n := scanLimit()
	run.workers.Add(n)
	for i := 0; i < n; i++ {
		go run.worker()
	}

	rootTask := &dirTask{path: root, isRoot: true}
	run.enqueue(rootTask)
	<-run.done

	// 置停并唤醒空闲 worker 退出，等它们全部返回再读取共享状态。
	run.mu.Lock()
	run.stopped = true
	run.cond.Broadcast()
	run.mu.Unlock()
	run.workers.Wait()

	if run.fail != nil {
		return nil, run.fail
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	run.emit(true)
	st := run.dirstate[root]
	if st == nil {
		return nil, fmt.Errorf("扫描未产生结果: %s", root)
	}
	res := &Result{
		SchemaVersion:   SchemaVersion,
		Root:            root,
		ScannedAt:       now(),
		TotalBytes:      st.bytes,
		TotalEntryCount: st.files + int64(run.visitedDirs.Load()),
		SkippedCount:    run.skipped.Load(),
		Coverage:        run.coverageSnapshot(),
		Entries:         run.rootEnts,
	}
	sort.Slice(res.Entries, func(i, j int) bool {
		if res.Entries[i].Bytes != res.Entries[j].Bytes {
			return res.Entries[i].Bytes > res.Entries[j].Bytes
		}
		return res.Entries[i].Name < res.Entries[j].Name
	})
	res.Hierarchy = run.buildHierarchy()
	res.Dirs = run.dirRecords()
	res.DirsTruncated = run.dirstateTruncated
	return res, nil
}

// dirRecords 导出全部目录聚合（按路径排序供稳定 diff），超出
// SnapshotDirsLimit 时截断并标记 Truncated。
func (r *scanRun) dirRecords() []DirRecord {
	paths := make([]string, 0, len(r.dirstate))
	for p := range r.dirstate {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	limit := SnapshotDirsLimit
	out := make([]DirRecord, 0, len(paths))
	for _, p := range paths {
		if len(out) >= limit {
			r.dirstateTruncated = true
			break
		}
		st := r.dirstate[p]
		out = append(out, DirRecord{Path: p, Bytes: st.bytes, FileCount: st.files, Identity: st.identity})
	}
	return out
}

func (r *scanRun) worker() {
	defer r.workers.Done()
	for {
		r.mu.Lock()
		for len(r.queue) == 0 && !r.stopped {
			r.idle++
			r.cond.Wait()
			r.idle--
		}
		if len(r.queue) == 0 {
			r.mu.Unlock()
			return
		}
		t := r.queue[len(r.queue)-1]
		r.queue = r.queue[:len(r.queue)-1]
		r.mu.Unlock()
		r.process(t)
	}
}

// enqueue 入队一个目录任务。已停止时丢弃（结果将被丢弃，无需维护计数）。
func (r *scanRun) enqueue(t *dirTask) {
	r.mu.Lock()
	if r.stopped {
		r.mu.Unlock()
		return
	}
	r.queue = append(r.queue, t)
	r.cond.Signal()
	r.mu.Unlock()
}

// process 处理一个目录任务：读目录、聚合文件、派生子任务；子任务全部
// 折叠后沿父链向上完成。
func (r *scanRun) process(t *dirTask) {
	if r.ctx.Err() != nil {
		return
	}
	r.setCurrent(t.path)
	r.emit(false)

	st := &t.st
	if fi, err := os.Lstat(t.path); err == nil {
		r.mu.Lock()
		st.modTime = fi.ModTime().UnixMilli()
		st.identity = identity.FromInfo(fi)
		r.mu.Unlock()
	}

	// dirindex 命中：整目录复用缓存，不再下钻（根目录必须展开条目）。
	if !t.isRoot && r.s.DirIndex != nil {
		if b, c, ok := r.s.DirIndex.Lookup(t.path); ok {
			r.bytesScanned.Add(b)
			r.filesChecked.Add(int64(c))
			r.mu.Lock()
			st.bytes, st.files, st.cached = b, int64(c), true
			r.mu.Unlock()
			r.complete(t)
			return
		}
	}

	ents, err := os.ReadDir(t.path)
	if err != nil {
		r.mu.Lock()
		if os.IsPermission(err) {
			r.coverage.PermissionDenied++
		} else {
			r.coverage.ReadErrors++
		}
		r.mu.Unlock()
		r.skipped.Add(1)
		st.dirtyRead = true
		r.complete(t)
		return
	}
	r.visitedDirs.Add(1)

	if t.isRoot {
		r.mu.Lock()
		r.rootEnts = make([]EntryInfo, 0, len(ents))
		r.mu.Unlock()
	}

	var spawn []*dirTask
	for _, ent := range ents {
		if r.ctx.Err() != nil {
			st.dirtyRead = true
			break
		}
		path := filepath.Join(t.path, ent.Name())
		info, err := ent.Info() // lstat 语义：符号链接返回链接自身
		if err != nil {
			r.countReadError()
			r.skipped.Add(1)
			continue
		}
		mode := info.Mode()
		switch {
		case mode&os.ModeSymlink != 0:
			// 符号链接一律不跟随，计入覆盖缺口。
			r.countLinkOrMount()
			r.skipped.Add(1)
			continue
		case !info.IsDir() && mode&os.ModeType != 0:
			// 套接字、FIFO 等特殊文件不占用目录空间语义，跳过不计数。
			continue
		case info.IsDir():
			// 跨挂载点不深入：另一个文件系统的空间不属于本次分析范围。
			if devOf(info) != r.rootDev {
				r.countLinkOrMount()
				r.skipped.Add(1)
				continue
			}
			r.mu.Lock()
			r.children[t.path] = append(r.children[t.path], path)
			r.mu.Unlock()
			kid := &dirTask{path: path, parent: t}
			spawn = append(spawn, kid)
			continue
		}
		// 常规文件：硬链接全局去重，只计一次。
		bytes := allocatedBytes(info)
		if dev, ino, linked := fileID(info); linked && r.seenLink(dev, ino) {
			bytes = 0
		}
		r.filesChecked.Add(1)
		r.bytesScanned.Add(bytes)
		r.mu.Lock()
		st.bytes += bytes
		st.files++
		if t.isRoot {
			r.rootEnts = append(r.rootEnts, EntryInfo{
				Name: ent.Name(), Path: path, Bytes: bytes, FileCount: 1,
				ModifiedAt: info.ModTime().UnixMilli(), Identity: identity.FromInfo(info),
			})
		}
		r.mu.Unlock()
	}

	r.mu.Lock()
	t.processed = true
	t.pending += len(spawn)
	t.dirKids = spawn
	ready := t.pending == 0
	r.mu.Unlock()
	for _, kid := range spawn {
		// 取消后 enqueue 丢弃任务，父计数不再收敛；结果随 done 关闭被丢弃。
		r.enqueue(kid)
	}
	r.maybeEmit()
	if ready {
		r.complete(t)
	}
}

// complete 在任务就绪（已处理完且子任务全部折叠）后收尾，并沿父链向上
// 折叠、递减 pending，直到某个祖先尚未就绪或抵达根。
func (r *scanRun) complete(t *dirTask) {
	for {
		r.finishTask(t)
		p := t.parent
		if p == nil {
			r.doneOnce.Do(func() { close(r.done) })
			return
		}
		r.mu.Lock()
		p.st.bytes += t.st.bytes
		p.st.files += t.st.files
		if t.st.dirtyRead {
			p.st.dirtyRead = true
		}
		p.pending--
		ready := p.pending == 0 && p.processed
		r.mu.Unlock()
		if !ready {
			return
		}
		t = p
	}
}

// finishTask 把完成的目录写入状态表；根目录据此补齐条目列表中的目录项。
func (r *scanRun) finishTask(t *dirTask) {
	if t.isRoot {
		r.mu.Lock()
		for _, kid := range t.dirKids {
			r.rootEnts = append(r.rootEnts, EntryInfo{
				Name: filepath.Base(kid.path), Path: kid.path,
				Bytes: kid.st.bytes, FileCount: kid.st.files,
				ModifiedAt: kid.st.modTime, IsDir: true, Identity: kid.st.identity,
			})
		}
		r.mu.Unlock()
	}
	// 只有完整遍历（未取消、子树无读取失败）才回填目录缓存；缓存命中
	// 的目录无需重写记录。
	if r.ctx.Err() == nil && !t.st.dirtyRead && !t.st.cached && !t.isRoot && r.s.DirIndex != nil {
		r.s.DirIndex.Put(t.path, t.st.bytes, int(t.st.files), r.start)
	}
	r.mu.Lock()
	r.dirstate[t.path] = &t.st
	r.mu.Unlock()
	t.dirKids = nil // 释放子任务引用；聚合已折叠进父/根条目
}

func (r *scanRun) seenLink(dev, ino uint64) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := linkKey{dev: dev, ino: ino}
	if _, found := r.links[key]; found {
		return true
	}
	r.links[key] = struct{}{}
	return false
}

func (r *scanRun) countReadError() {
	r.mu.Lock()
	r.coverage.ReadErrors++
	r.mu.Unlock()
}

func (r *scanRun) countLinkOrMount() {
	r.mu.Lock()
	r.coverage.LinkOrMount++
	r.mu.Unlock()
}

func (r *scanRun) coverageSnapshot() Coverage {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.coverage
}

func (r *scanRun) setCurrent(dir string) {
	r.currentPath.Store(dir)
}

func (r *scanRun) now() time.Time {
	if r.s.Now != nil {
		return r.s.Now()
	}
	return time.Now()
}

// maybeEmit 在文件循环内按节流间隔发布进度。
func (r *scanRun) maybeEmit() { r.emit(false) }

// emit 发布进度，最多每 progressInterval 一次；final 不受节流约束。
func (r *scanRun) emit(final bool) {
	if r.s.Progress == nil {
		return
	}
	nowMs := r.now().UnixMilli()
	if final {
		r.lastEmitMs.Store(nowMs)
		r.deliver(true)
		return
	}
	last := r.lastEmitMs.Load()
	if nowMs-last < progressInterval.Milliseconds() || !r.lastEmitMs.CompareAndSwap(last, nowMs) {
		return
	}
	r.deliver(false)
}

func (r *scanRun) deliver(final bool) {
	path, _ := r.currentPath.Load().(string)
	r.s.Progress(Progress{
		CurrentPath:  path,
		FilesChecked: r.filesChecked.Load(),
		BytesScanned: r.bytesScanned.Load(),
		ElapsedMs:    r.now().Sub(r.start).Milliseconds(),
		Finished:     final,
	})
}

// buildHierarchy 从目录状态构建有界层级树：深度 ≤ HierarchyMaxDepth、
// 每层子节点按字节降序取前 HierarchyMaxChildren、全局节点预算
// HierarchyMaxNodes。被截断的子树只保留自身聚合，不再展开。
func (r *scanRun) buildHierarchy() *DirNode {
	budget := HierarchyMaxNodes
	return r.nodeFor(r.root, 1, &budget)
}

func (r *scanRun) nodeFor(dir string, depth int, budget *int) *DirNode {
	node := &DirNode{Name: filepath.Base(dir), Path: dir}
	if st := r.dirstate[dir]; st != nil {
		node.Bytes, node.FileCount = st.bytes, st.files
	}
	if depth >= HierarchyMaxDepth || *budget <= 1 {
		return node
	}
	kids := r.children[dir]
	if len(kids) == 0 {
		return node
	}
	sort.Slice(kids, func(i, j int) bool {
		bi, bj := int64(0), int64(0)
		if s := r.dirstate[kids[i]]; s != nil {
			bi = s.bytes
		}
		if s := r.dirstate[kids[j]]; s != nil {
			bj = s.bytes
		}
		return bi > bj
	})
	if len(kids) > HierarchyMaxChildren {
		kids = kids[:HierarchyMaxChildren]
	}
	for _, kid := range kids {
		if *budget <= 1 {
			break
		}
		*budget--
		node.Children = append(node.Children, r.nodeFor(kid, depth+1, budget))
	}
	return node
}

func scanLimit() int {
	n := runtime.NumCPU() * 2
	if n > 8 {
		n = 8
	}
	if n < 2 {
		n = 2
	}
	return n
}
