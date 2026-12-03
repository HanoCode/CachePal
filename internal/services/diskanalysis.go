package services

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/HanoCode/CachePal/internal/core/clean"
	"github.com/HanoCode/CachePal/internal/core/dirindex"
	"github.com/HanoCode/CachePal/internal/core/diskanalysis"
	"github.com/HanoCode/CachePal/internal/core/identity"
	"github.com/HanoCode/CachePal/internal/core/scan"
	"github.com/HanoCode/CachePal/internal/core/trash"
)

// DiskVolumeDTO 是一个可分析的存储卷。
type DiskVolumeDTO struct {
	Name           string `json:"name"`
	MountPoint     string `json:"mountPoint"`
	TotalBytes     uint64 `json:"totalBytes"`
	AvailableBytes uint64 `json:"availableBytes"`
	UsedBytes      uint64 `json:"usedBytes"`
}

// DiskVolumeListDTO 卷列表；Denied 表示开关未启用。
type DiskVolumeListDTO struct {
	Denied  bool            `json:"denied"`
	Volumes []DiskVolumeDTO `json:"volumes"`
}

// DiskFoldersDTO 标准文件夹与最近分析路径。
type DiskFoldersDTO struct {
	Denied  bool     `json:"denied"`
	Home    string   `json:"home"`
	Folders []string `json:"folders"`
	Recent  []string `json:"recent"`
}

// DiskCoverageDTO 是扫描覆盖缺口的计数。
type DiskCoverageDTO struct {
	PermissionDenied int64 `json:"permissionDenied"`
	ReadErrors       int64 `json:"readErrors"`
	LinkOrMount      int64 `json:"linkOrMount"`
}

// DiskScanDoneDTO 是扫描结束事件。Cancelled 表示用户取消；Error 非空表示失败。
// 结果本体经 Result(scanID) 拉取（避免巨型事件负载）。
type DiskScanDoneDTO struct {
	TaskID          string          `json:"taskId"`
	ScanID          string          `json:"scanId"`
	Root            string          `json:"root"`
	Cancelled       bool            `json:"cancelled"`
	Error           string          `json:"error,omitempty"`
	TotalBytes      int64           `json:"totalBytes"`
	TotalEntryCount int64           `json:"totalEntryCount"`
	SkippedCount    int64           `json:"skippedCount"`
	Coverage        DiskCoverageDTO `json:"coverage"`
}

// DiskEntryDTO 是一条可见条目。
type DiskEntryDTO struct {
	Name       string `json:"name"`
	Path       string `json:"path"`
	Bytes      int64  `json:"bytes"`
	FileCount  int64  `json:"fileCount"`
	IsDir      bool   `json:"isDir"`
	ModifiedAt int64  `json:"modifiedAt"`
}

// DiskDirNodeDTO 是层级树节点。
type DiskDirNodeDTO struct {
	Name      string           `json:"name"`
	Path      string           `json:"path"`
	Bytes     int64            `json:"bytes"`
	FileCount int64            `json:"fileCount"`
	Children  []DiskDirNodeDTO `json:"children"`
}

// DiskAnalysisResultDTO 是一次扫描的完整结果（可见条目 + 层级树）。
// 余量条目经 Remainder 分页获取；Denied 表示开关未启用。
type DiskAnalysisResultDTO struct {
	Denied          bool            `json:"denied"`
	Error           string          `json:"error,omitempty"`
	ScanID          string          `json:"scanId"`
	Root            string          `json:"root"`
	ScannedAt       string          `json:"scannedAt"`
	TotalBytes      int64           `json:"totalBytes"`
	TotalEntryCount int64           `json:"totalEntryCount"`
	SkippedCount    int64           `json:"skippedCount"`
	Coverage        DiskCoverageDTO `json:"coverage"`
	Entries         []DiskEntryDTO  `json:"entries"`
	RemainderCount  int             `json:"remainderCount"`
	Hierarchy       *DiskDirNodeDTO `json:"directoryHierarchy"`
}

// DiskShallowDTO 是一次逐层展开的结果。
// QuickPath 为 true 表示走的是系统索引（只覆盖已索引文件，体积可能偏小），
// 前端必须据此提示，不得当成完整结果。
type DiskShallowDTO struct {
	Denied     bool            `json:"denied"`
	Root       string          `json:"root"`
	Mode       string          `json:"mode"`
	ScannedAt  string          `json:"scannedAt"`
	Entries    []DiskEntryDTO  `json:"entries"`
	TotalBytes int64           `json:"totalBytes"`
	QuickPath  bool            `json:"quickPath"`
	Coverage   DiskCoverageDTO `json:"coverage"`
}

// DiskRemainderPageDTO 是余量分页。
type DiskRemainderPageDTO struct {
	Denied  bool           `json:"denied"`
	Error   string         `json:"error,omitempty"`
	Entries []DiskEntryDTO `json:"entries"`
	Total   int            `json:"total"`
}

// DiskSnapshotMetaDTO 是一份快照的元数据。
type DiskSnapshotMetaDTO struct {
	ID              string `json:"id"`
	Root            string `json:"root"`
	ScannedAt       string `json:"scannedAt"`
	TotalBytes      int64  `json:"totalBytes"`
	TotalEntryCount int64  `json:"totalEntryCount"`
	Truncated       bool   `json:"truncated"`
}

// DiskSnapshotListDTO 是某根路径的快照列表（新→旧）。
type DiskSnapshotListDTO struct {
	Denied    bool                  `json:"denied"`
	Root      string                `json:"root"`
	Error     string                `json:"error,omitempty"`
	Snapshots []DiskSnapshotMetaDTO `json:"snapshots"`
}

// DiskDirDeltaDTO 是一条目录级差异。
type DiskDirDeltaDTO struct {
	Path       string `json:"path"`
	BytesA     int64  `json:"bytesA"`
	BytesB     int64  `json:"bytesB"`
	DeltaBytes int64  `json:"deltaBytes"`
	FilesA     int64  `json:"filesA"`
	FilesB     int64  `json:"filesB"`
	Added      bool   `json:"added"`
	Removed    bool   `json:"removed"`
}

// DiskDiffDTO 是两次快照的对比结果。
type DiskDiffDTO struct {
	Denied          bool              `json:"denied"`
	Error           string            `json:"error,omitempty"`
	Root            string            `json:"root"`
	ScannedAtA      string            `json:"scannedAtA"`
	ScannedAtB      string            `json:"scannedAtB"`
	TotalBytesA     int64             `json:"totalBytesA"`
	TotalBytesB     int64             `json:"totalBytesB"`
	TotalDeltaBytes int64             `json:"totalDeltaBytes"`
	ChangedCount    int64             `json:"changedCount"`
	AddedCount      int64             `json:"addedCount"`
	RemovedCount    int64             `json:"removedCount"`
	Truncated       bool              `json:"truncated"`
	Dirs            []DiskDirDeltaDTO `json:"dirs"`
}

// diskSession 是删除校验用的会话快照：路径 → 扫描时大小/是否目录。
type diskSession struct {
	sizes      map[string]int64
	isDir      map[string]bool
	identities map[string]identity.FileIdentity
}

// DiskAnalysisService 提供「磁盘空间分析」（系统维护模块，参考 temp/mangodisk）。
// 只读扫描：du 语义（allocated）、硬链接去重、跨挂载点不深入；跳过一律计数。
// 删除仅支持移入回收站，复用大文件清理同款 fileclean 管线（会话内路径 +
// 大小未变 + safety 拦截 + 回收站可用性闸门 + 撤销），不提供永久删除。
// 空间变化以本地快照对比实现（本项目自设计）。
type DiskAnalysisService struct {
	ctx           context.Context
	Settings      *SettingsService
	CustomCleanup *CustomCleanupService

	session   *diskanalysis.Session
	snapshots *diskanalysis.SnapStore
	index     *dirindex.Index
	executor  clean.Executor
	history   []HistoryDTO
	taskRuns  map[string][]clean.Result

	mu    sync.Mutex
	disk  map[string]*diskSession // scanID → 删除校验会话
	order []string

	scanMu     sync.Mutex
	scanCancel context.CancelFunc
	scanTaskID string
	scanWG     sync.WaitGroup
	stopping   bool
}

var (
	diskDataDir = func() string {
		home := homeDir()
		if home == "" {
			return ""
		}
		return filepath.Join(home, ".cachepal", "diskanalysis")
	}()
	diskSnapshotDir = func() string {
		if diskDataDir == "" {
			return ""
		}
		return filepath.Join(diskDataDir, "snapshots")
	}()
	diskDirIndexPath = func() string {
		if diskDataDir == "" {
			return ""
		}
		return filepath.Join(diskDataDir, "dirindex.json")
	}()
)

var _ interface {
	ServiceStartup(context.Context, application.ServiceOptions) error
} = (*DiskAnalysisService)(nil)

// ServiceStartup 装配会话表、快照存储、目录缓存与删除底座（与
// largefiles/duplicates 同款 fileclean 构造）。
func (s *DiskAnalysisService) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	s.ctx = ctx
	s.session = diskanalysis.NewSession()
	s.snapshots = &diskanalysis.SnapStore{Dir: diskSnapshotDir}
	if diskDirIndexPath != "" {
		s.index = dirindex.Open(dirindex.FileStore{Path: diskDirIndexPath})
	} else {
		s.index = dirindex.Open(nil)
	}
	s.executor = clean.NewLocal(newSkillsPolicy(), trash.New())
	s.history = loadFileCleanHistory("diskanalysis")
	s.taskRuns = map[string][]clean.Result{}
	s.disk = map[string]*diskSession{}
	return nil
}

// ServiceShutdown 等待已完成扫描的后台快照写入，关闭期间不再接收新任务。
func (s *DiskAnalysisService) ServiceShutdown() error {
	s.scanMu.Lock()
	s.stopping = true
	if s.scanCancel != nil {
		s.scanCancel()
	}
	s.scanMu.Unlock()
	s.scanWG.Wait()
	return nil
}

// gate 返回开关是否启用。
func (s *DiskAnalysisService) gate() bool {
	return SettingBool(s.Settings, "sysmaintDisk")
}

// SelectFolder 打开原生目录选择器，返回所选目录（取消返回空串）。
func (s *DiskAnalysisService) SelectFolder() string {
	app := application.Get()
	if app == nil {
		return ""
	}
	path, err := app.Dialog.OpenFile().
		CanChooseDirectories(true).
		CanChooseFiles(false).
		CanCreateDirectories(true).
		SetTitle("选择要分析的文件夹").
		PromptForSingleSelection()
	if err != nil || path == "" {
		return ""
	}
	return path
}

// Volumes 返回可分析的本地卷列表。
func (s *DiskAnalysisService) Volumes() DiskVolumeListDTO {
	if !s.gate() {
		return DiskVolumeListDTO{Denied: true, Volumes: []DiskVolumeDTO{}}
	}
	vols := diskanalysis.Volumes()
	out := make([]DiskVolumeDTO, len(vols))
	for i, v := range vols {
		out[i] = DiskVolumeDTO{Name: v.Name, MountPoint: v.MountPoint, TotalBytes: v.TotalBytes, AvailableBytes: v.AvailableBytes, UsedBytes: v.UsedBytes}
	}
	return DiskVolumeListDTO{Volumes: out}
}

// StandardFolders 返回标准文件夹（home/下载/桌面/文稿）与最近分析过的根路径。
func (s *DiskAnalysisService) StandardFolders() DiskFoldersDTO {
	home := homeDir()
	if !s.gate() {
		return DiskFoldersDTO{Denied: true, Home: home, Folders: []string{}, Recent: []string{}}
	}
	folders := []string{}
	if home != "" {
		folders = append(folders, home,
			filepath.Join(home, "Downloads"),
			filepath.Join(home, "Desktop"),
			filepath.Join(home, "Documents"),
		)
	}
	recent := []string{}
	if s.snapshots != nil {
		seen := map[string]bool{}
		for _, root := range recentDiskRoots(s.snapshots) {
			if !seen[root] {
				seen[root] = true
				recent = append(recent, root)
			}
		}
	}
	return DiskFoldersDTO{Home: home, Folders: folders, Recent: recent}
}

// recentDiskRoots 从快照存储反推最近分析过的根路径（新→旧）。
func recentDiskRoots(store *diskanalysis.SnapStore) []string {
	type item struct {
		root string
		at   time.Time
	}
	items := []item{}
	for _, root := range store.Roots() {
		metas := store.List(root)
		if len(metas) > 0 {
			items = append(items, item{root: root, at: metas[0].ScannedAt})
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].at.After(items[j].at) })
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.root
	}
	return out
}

// ScanShallow 逐层展开 dir 的直接子项，返回该层的条目与总体积。
// mode="quick" 走系统索引（仅 macOS，速度快但只覆盖已索引文件）；
// 其他值走完整测量。快速路径不可用时返回 ErrQuickPathUnavailable，
// 由前端提示并回退，绝不在服务端悄悄改用完整扫描冒充快速结果。
//
// 这是一次性调用（不进入会话表、不落快照）：它只服务于下钻交互，
// 删除校验仍然只认 StartScan 建立的会话。
func (s *DiskAnalysisService) ScanShallow(dir string, mode string) (DiskShallowDTO, error) {
	if !s.gate() {
		return DiskShallowDTO{Denied: true}, nil
	}
	if strings.TrimSpace(dir) == "" {
		return DiskShallowDTO{}, fmt.Errorf("未指定目录")
	}
	shallowMode := diskanalysis.ModeShallowFull
	if mode == "quick" {
		shallowMode = diskanalysis.ModeQuickShallow
	}
	res, err := (&diskanalysis.Scanner{Root: dir, DirIndex: s.index}).ScanShallow(s.ctx, dir, shallowMode)
	if err != nil {
		return DiskShallowDTO{}, err
	}
	entries := make([]DiskEntryDTO, len(res.Entries))
	for i, e := range res.Entries {
		entries[i] = DiskEntryDTO{
			Name: e.Name, Path: e.Path, Bytes: e.Bytes, FileCount: e.FileCount,
			IsDir: e.IsDir, ModifiedAt: e.ModifiedAt,
		}
	}
	return DiskShallowDTO{
		Root:       res.Root,
		Mode:       string(res.Mode),
		ScannedAt:  res.ScannedAt.Format(time.RFC3339),
		Entries:    entries,
		TotalBytes: res.TotalBytes,
		QuickPath:  res.Coverage.QuickPath,
		Coverage: DiskCoverageDTO{
			PermissionDenied: res.Coverage.PermissionDenied,
			ReadErrors:       res.Coverage.ReadErrors,
			LinkOrMount:      res.Coverage.LinkOrMount,
		},
	}, nil
}

// IsQuickScanUnavailable 报告错误是否表示快速路径不可用（前端据此提示回退）。
func IsQuickScanUnavailable(err error) bool {
	return diskanalysis.IsQuickUnavailable(err)
}

// StartScan 在后台扫描 root，进度经 sysmaint:diskanalysis:progress 推送
// （后端 100ms 节流），结束经 sysmaint:diskanalysis:done。返回 taskID；
// 开关未启用返回空串。
func (s *DiskAnalysisService) StartScan(root string) string {
	if !s.gate() || strings.TrimSpace(root) == "" {
		return ""
	}
	s.scanMu.Lock()
	if s.stopping {
		s.scanMu.Unlock()
		return ""
	}
	if s.scanCancel != nil {
		s.scanCancel()
	}
	ctx, cancel := context.WithCancel(s.ctx)
	s.scanCancel = cancel
	taskID := newTaskID()
	s.scanTaskID = taskID
	s.scanWG.Add(1)
	s.scanMu.Unlock()
	go func() {
		defer s.scanWG.Done()
		s.runScan(ctx, taskID, root)
	}()
	return taskID
}

// CancelScan 取消当前磁盘分析扫描。扫描只读取文件信息，取消不删不改。
func (s *DiskAnalysisService) CancelScan() bool {
	s.scanMu.Lock()
	defer s.scanMu.Unlock()
	if s.scanCancel == nil {
		return false
	}
	s.scanCancel()
	s.scanCancel = nil
	return true
}

func (s *DiskAnalysisService) emitDisk(name string, payload interface{}) {
	app := application.Get()
	if app != nil && s.ctx != nil {
		_ = app.Event.Emit(name, payload)
	}
}

func (s *DiskAnalysisService) runScan(ctx context.Context, taskID, root string) {
	s.emitDisk("sysmaint:diskanalysis:progress", FileCleanProgressDTO{TaskID: taskID, Stage: "analyzing"})
	res, err := (&diskanalysis.Scanner{
		Root:     root,
		DirIndex: s.index,
		Progress: func(p diskanalysis.Progress) {
			s.emitDisk("sysmaint:diskanalysis:progress", FileCleanProgressDTO{
				TaskID:       taskID,
				Stage:        "analyzing",
				CurrentPath:  p.CurrentPath,
				FilesScanned: p.FilesChecked,
				BytesScanned: p.BytesScanned,
				ElapsedMs:    p.ElapsedMs,
			})
		},
	}).Scan(ctx)
	if ctx.Err() != nil {
		s.emitDisk("sysmaint:diskanalysis:done", DiskScanDoneDTO{TaskID: taskID, Root: root, Cancelled: true})
		return
	}
	if err != nil {
		s.emitDisk("sysmaint:diskanalysis:done", DiskScanDoneDTO{TaskID: taskID, Root: root, Error: scanErrorText(err)})
		return
	}
	res.ScanID = taskID
	s.session.Put(res)
	s.storeDiskSession(res)

	s.emitDisk("sysmaint:diskanalysis:done", DiskScanDoneDTO{
		TaskID:          taskID,
		ScanID:          res.ScanID,
		Root:            res.Root,
		TotalBytes:      res.TotalBytes,
		TotalEntryCount: res.TotalEntryCount,
		SkippedCount:    res.SkippedCount,
		Coverage: DiskCoverageDTO{
			PermissionDenied: res.Coverage.PermissionDenied,
			ReadErrors:       res.Coverage.ReadErrors,
			LinkOrMount:      res.Coverage.LinkOrMount,
		},
	})
	// 快照失败只影响「空间变化」，不影响本次分析结果。
	if snap := diskanalysis.SnapshotFromResult(res, taskID); snap != nil && s.snapshots != nil {
		_ = s.snapshots.Save(snap)
	}
	if s.index != nil {
		_ = s.index.Flush()
	}
}

// storeDiskSession 记录删除校验会话（路径→扫描时大小，上限 8 个 FIFO 淘汰）。
func (s *DiskAnalysisService) storeDiskSession(res *diskanalysis.Result) {
	sess := &diskSession{sizes: map[string]int64{}, isDir: map[string]bool{}, identities: map[string]identity.FileIdentity{}}
	for _, e := range res.Entries {
		sess.sizes[e.Path] = e.Bytes
		sess.isDir[e.Path] = e.IsDir
		sess.identities[e.Path] = e.Identity
	}
	for _, d := range res.Dirs {
		// 顶层条目已在上面登记（含 isDir）。快照里的 Dirs 是全量目录聚合，
		// 会覆盖同名条目；因此这里必须保留已有的 isDir 判定，否则目录会被
		// 当成文件走身份严格校验——目录的 size/mtime 随内容变化，必然误拒。
		if isDir, found := sess.isDir[d.Path]; found && isDir {
			sess.sizes[d.Path] = d.Bytes
			continue
		}
		sess.sizes[d.Path] = d.Bytes
		sess.isDir[d.Path] = true
		sess.identities[d.Path] = d.Identity
	}
	s.mu.Lock()
	s.disk[res.ScanID] = sess
	s.order = append(s.order, res.ScanID)
	for len(s.order) > 8 {
		oldest := s.order[0]
		s.order = s.order[1:]
		delete(s.disk, oldest)
	}
	s.mu.Unlock()
}

func (s *DiskAnalysisService) diskSession(scanID string) *diskSession {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.disk[scanID]
}

// Result 返回一次扫描的结果（可见条目 + 层级树）。
func (s *DiskAnalysisService) Result(scanID string) DiskAnalysisResultDTO {
	if !s.gate() {
		return DiskAnalysisResultDTO{Denied: true, Entries: []DiskEntryDTO{}}
	}
	res, ok := s.session.Get(scanID)
	if !ok {
		return DiskAnalysisResultDTO{Error: "扫描结果不存在或已过期", Entries: []DiskEntryDTO{}}
	}
	return resultToDTO(res)
}

// resultToDTO 投影会话结果：条目截断为可见上限，余量计数随 DTO 下发。
func resultToDTO(res *diskanalysis.Result) DiskAnalysisResultDTO {
	visible := res.Entries
	remainder := 0
	if len(visible) > diskanalysis.VisibleEntryLimit {
		visible = visible[:diskanalysis.VisibleEntryLimit]
		remainder = len(res.Entries) - diskanalysis.VisibleEntryLimit
	}
	entries := make([]DiskEntryDTO, len(visible))
	for i, e := range visible {
		entries[i] = DiskEntryDTO{Name: e.Name, Path: e.Path, Bytes: e.Bytes, FileCount: e.FileCount, IsDir: e.IsDir, ModifiedAt: e.ModifiedAt}
	}
	return DiskAnalysisResultDTO{
		ScanID:          res.ScanID,
		Root:            res.Root,
		ScannedAt:       res.ScannedAt.Format(time.RFC3339),
		TotalBytes:      res.TotalBytes,
		TotalEntryCount: res.TotalEntryCount,
		SkippedCount:    res.SkippedCount,
		Coverage: DiskCoverageDTO{
			PermissionDenied: res.Coverage.PermissionDenied,
			ReadErrors:       res.Coverage.ReadErrors,
			LinkOrMount:      res.Coverage.LinkOrMount,
		},
		Entries:        entries,
		RemainderCount: remainder,
		Hierarchy:      nodeToDTO(res.Hierarchy),
	}
}

func nodeToDTO(n *diskanalysis.DirNode) *DiskDirNodeDTO {
	if n == nil {
		return nil
	}
	out := &DiskDirNodeDTO{Name: n.Name, Path: n.Path, Bytes: n.Bytes, FileCount: n.FileCount, Children: []DiskDirNodeDTO{}}
	for _, c := range n.Children {
		out.Children = append(out.Children, *nodeToDTO(c))
	}
	return out
}

// Remainder 分页返回可见条目之外的隐藏条目。
func (s *DiskAnalysisService) Remainder(scanID string, offset, limit int) DiskRemainderPageDTO {
	if !s.gate() {
		return DiskRemainderPageDTO{Denied: true, Entries: []DiskEntryDTO{}}
	}
	page, total, ok := s.session.Remainder(scanID, offset, limit)
	if !ok {
		return DiskRemainderPageDTO{Error: "扫描结果不存在或已过期", Entries: []DiskEntryDTO{}}
	}
	entries := make([]DiskEntryDTO, len(page))
	for i, e := range page {
		entries[i] = DiskEntryDTO{Name: e.Name, Path: e.Path, Bytes: e.Bytes, FileCount: e.FileCount, IsDir: e.IsDir, ModifiedAt: e.ModifiedAt}
	}
	return DiskRemainderPageDTO{Entries: entries, Total: total}
}

// Snapshots 返回某根路径的快照元数据（新→旧），供「空间变化」选择对比。
func (s *DiskAnalysisService) Snapshots(root string) DiskSnapshotListDTO {
	if !s.gate() {
		return DiskSnapshotListDTO{Denied: true, Snapshots: []DiskSnapshotMetaDTO{}}
	}
	metas := s.snapshots.List(root)
	out := make([]DiskSnapshotMetaDTO, len(metas))
	for i, m := range metas {
		out[i] = DiskSnapshotMetaDTO{ID: m.ID, Root: m.Root, ScannedAt: m.ScannedAt.Format(time.RFC3339), TotalBytes: m.TotalBytes, TotalEntryCount: m.TotalEntryCount, Truncated: m.Truncated}
	}
	return DiskSnapshotListDTO{Root: root, Snapshots: out}
}

// Diff 对比同根路径的两份快照（a 为基线，b 为当前）。
func (s *DiskAnalysisService) Diff(root, idA, idB string) DiskDiffDTO {
	if !s.gate() {
		return DiskDiffDTO{Denied: true, Dirs: []DiskDirDeltaDTO{}}
	}
	sa, okA := s.snapshots.Load(root, idA)
	sb, okB := s.snapshots.Load(root, idB)
	if !okA || !okB {
		return DiskDiffDTO{Error: "快照不存在或已损坏", Dirs: []DiskDirDeltaDTO{}}
	}
	d, ok := diskanalysis.DiffSnapshots(sa, sb)
	if !ok {
		return DiskDiffDTO{Error: "快照无法对比", Dirs: []DiskDirDeltaDTO{}}
	}
	dirs := make([]DiskDirDeltaDTO, len(d.Dirs))
	for i, x := range d.Dirs {
		dirs[i] = DiskDirDeltaDTO{Path: x.Path, BytesA: x.BytesA, BytesB: x.BytesB, DeltaBytes: x.DeltaBytes, FilesA: x.FilesA, FilesB: x.FilesB, Added: x.Added, Removed: x.Removed}
	}
	return DiskDiffDTO{
		Root: d.Root, ScannedAtA: d.ScannedAtA.Format(time.RFC3339), ScannedAtB: d.ScannedAtB.Format(time.RFC3339),
		TotalBytesA: d.TotalBytesA, TotalBytesB: d.TotalBytesB, TotalDeltaBytes: d.TotalDeltaBytes,
		ChangedCount: d.ChangedCount, AddedCount: d.AddedCount, RemovedCount: d.RemovedCount,
		Truncated: d.Truncated, Dirs: dirs,
	}
}

// Reveal 在系统文件管理器中定位显示路径（只读操作）。
func (s *DiskAnalysisService) Reveal(path string) string {
	if !s.gate() {
		return "磁盘空间分析未启用"
	}
	return diskanalysis.Reveal(path)
}

// diskEntryCandidate 把一条分析条目包装成 clean 管线候选（与 largeFileCandidate
// 同款：risk confirm，进回收站）。
// canonicalPath 返回路径的规范形式（解析符号链接后的真实路径）。
// 扫描器在 Scan 入口就对根路径做过 EvalSymlinks，会话里存的是规范路径；
// 删除时前端可能传来 /tmp/... 这类等价的符号链接写法，需要在比对前统一。
// 解析失败时返回错误，调用方必须按「不在会话内」处理（fail-closed）。
func canonicalPath(path string) (string, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	return filepath.Clean(resolved), nil
}

func diskEntryCandidate(path string, size int64, snapshots ...identity.FileIdentity) scan.Candidate {
	name := filepath.Base(path)
	snap := identity.Capture(path)
	if len(snapshots) > 0 {
		snap = snapshots[0]
	}
	return scan.Candidate{
		RuleID:       "disk-analysis:" + name,
		Name:         name,
		Risk:         "confirm",
		Kind:         "disk-analysis",
		Category:     "other",
		Paths:        []string{path},
		ExecutePaths: []string{path},
		SizeBytes:    size,
		ItemCount:    1,
		Identity:     []identity.FileIdentity{snap},
	}
}

// Delete 把分析结果中的条目移入回收站（可撤销）。路径必须在扫描会话内：
// 文件要求大小未变；目录只要求仍存在（目录聚合随内容变化，强校验会误拒）。
// safety 逐层拦截 protected 路径；回收站不可用时整体拒绝。不做永久删除。
func (s *DiskAnalysisService) Delete(scanID string, paths []string) FileCleanResultDTO {
	result := FileCleanResultDTO{TaskID: newTaskID(), Items: []FileCleanItemDTO{}}
	if !s.gate() {
		result.Items = append(result.Items, FileCleanItemDTO{Status: "failed", Note: "磁盘空间分析未启用"})
		result.FailedCount++
		return result
	}
	sess := s.diskSession(scanID)
	if sess == nil {
		result.Items = append(result.Items, FileCleanItemDTO{Status: "failed", Note: "扫描会话已失效，请重新扫描"})
		result.FailedCount++
		return result
	}
	// 会话内 + 大小未变（文件）+ 非受保护，三重校验（fail-closed）。
	protected := newSkillsPolicy().Check
	var cands []scan.Candidate
	seen := map[string]bool{}
	for _, p := range paths {
		if seen[p] {
			continue
		}
		seen[p] = true
		// 会话里存的是扫描根经 EvalSymlinks 后的真实路径（/tmp → /private/tmp）。
		// 前端传来的路径可能是另一种等价写法，因此：精确命中优先，
		// 否则规范化后再查一次。规范化失败即视为不在会话内（fail-closed）。
		// 之后的 isDir / identities 查找必须统一用这个 key，不能退回原始 p。
		key := p
		size, ok := sess.sizes[key]
		if !ok {
			if canon, err := canonicalPath(p); err == nil {
				key = canon
				size, ok = sess.sizes[key]
			}
		}
		if !ok {
			result.SkippedCount++
			result.Items = append(result.Items, FileCleanItemDTO{Path: p, Status: "skipped", Note: "路径不在扫描结果中"})
			continue
		}
		if err := protected(p); err != nil {
			result.SkippedCount++
			result.Items = append(result.Items, FileCleanItemDTO{Path: p, Status: "skipped", Note: "受保护的路径已跳过"})
			continue
		}
		// 目录：只要求仍存在（目录聚合随内容变化，强校验会误拒）。
		if sess.isDir[key] {
			if _, statErr := os.Lstat(p); statErr != nil {
				result.SkippedCount++
				result.Items = append(result.Items, FileCleanItemDTO{Path: p, Status: "skipped", Note: "目录已不存在，请重新扫描"})
				continue
			}
			cands = append(cands, diskEntryCandidate(p, size))
			continue
		}
		snap, ok := sess.identities[key]
		if !ok {
			result.SkippedCount++
			result.Items = append(result.Items, FileCleanItemDTO{Path: p, Status: "skipped", Note: "路径缺少扫描身份快照，请重新扫描"})
			continue
		}
		if err := identity.Verify(p, snap); err != nil {
			result.SkippedCount++
			result.Items = append(result.Items, FileCleanItemDTO{Path: p, Status: "skipped", Note: "条目已变化，请重新扫描"})
			continue
		}
		cands = append(cands, diskEntryCandidate(p, size, snap))
	}
	if len(cands) == 0 {
		return result
	}
	out, all := fileCleanDelete(s.ctx, s.executor, cands)
	s.mu.Lock()
	s.taskRuns[out.TaskID] = all
	if out.Undoable {
		_ = saveFileCleanUndo("diskanalysis", out.TaskID, all)
		// 会话对账：删除成功的路径移出会话，防止重复删除。
		for _, it := range out.Items {
			if it.Status == "deleted" {
				delete(sess.sizes, it.Path)
			}
		}
	}
	fileCleanRecord(&s.history, "diskanalysis", out)
	s.mu.Unlock()
	return out
}

// Undo 从回收站还原一次删除（与 largefiles/duplicates 同款）。
func (s *DiskAnalysisService) Undo(taskID string) bool {
	s.mu.Lock()
	results, ok := s.taskRuns[taskID]
	s.mu.Unlock()
	if !ok {
		results, _ = loadFileCleanUndo("diskanalysis", taskID)
		if len(results) == 0 {
			return false
		}
	}
	rep := s.executor.Undo(results)
	ok = rep != nil && len(rep.Failed) == 0
	if ok {
		discardFileCleanUndo("diskanalysis", taskID)
		s.mu.Lock()
		for i := range s.history {
			if s.history[i].ID == taskID {
				s.history[i].Undoable = false
				s.history[i].DeletedCount = 0
				s.history[i].ReclaimedBytes = 0
			}
		}
		_ = saveFileCleanHistory("diskanalysis", s.history)
		s.mu.Unlock()
	}
	return ok
}

// History 返回磁盘空间分析的删除记录，供统一历史页展示。
func (s *DiskAnalysisService) History() []HistoryDTO {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]HistoryDTO{}, s.history...)
}

// ClearHistory 清空磁盘分析删除历史（内存 + 持久化文件），供「空间变化历史」的清空入口。
func (s *DiskAnalysisService) ClearHistory() {
	s.mu.Lock()
	s.history = nil
	s.mu.Unlock()
	_ = saveFileCleanHistory("diskanalysis", nil)
}
