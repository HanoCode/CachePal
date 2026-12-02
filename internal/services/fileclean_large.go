package services

import (
	"context"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/HanoCode/CachePal/internal/core/clean"
	"github.com/HanoCode/CachePal/internal/core/identity"
	"github.com/HanoCode/CachePal/internal/core/largefiles"
	"github.com/HanoCode/CachePal/internal/core/scan"
	"github.com/HanoCode/CachePal/internal/core/trash"
)

// LargeFilesService 提供大文件清理（系统维护模块）。扫描只读；删除复用
// skills/uninstall 同款 clean 管线（safety gate → TOCTOU 身份复核 → 回收站），
// 回收站不可用整体拒绝。
//
// 扫描会话留在服务内按 scanID 引用（对齐参考实现 temp/mangodisk 的 session
// 模式）：改阈值走 Filter 内存重过滤不重扫；删除只接受会话内且大小未变的
// 路径，前端传来的任意路径一律拒绝。
type LargeFilesService struct {
	ctx           context.Context
	Settings      *SettingsService
	CustomCleanup *CustomCleanupService

	mu       sync.Mutex
	executor clean.Executor
	history  []HistoryDTO
	taskRuns map[string][]clean.Result

	// 会话上限 8 个，FIFO 淘汰（mangodisk 同款）。
	sessions map[string]*largeFilesSession
	order    []string

	scanMu     sync.Mutex
	scanner    *largefiles.Scanner
	scanTaskID string
}

type largeFilesSession struct {
	taskID        string
	scanner       *largefiles.Scanner
	sizes         map[string]int64 // path -> size（删除前比对，防漂移）
	identities    map[string]identity.FileIdentity
	roots         []string
	customEntries []LargeFileEntryDTO // 来自自定义规则扫描；scanner 为 nil 时用
}

var _ interface {
	ServiceStartup(context.Context, application.ServiceOptions) error
} = (*LargeFilesService)(nil)

// ServiceStartup 装配删除底座（与 skills/uninstall 同款构造）。
func (s *LargeFilesService) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	s.ctx = ctx
	s.executor = clean.NewLocal(newSkillsPolicy(), trash.New())
	s.taskRuns = map[string][]clean.Result{}
	s.history = loadFileCleanHistory("largefiles")
	s.sessions = map[string]*largeFilesSession{}
	return nil
}

// enabled 报告功能开关（fail-closed）。
func (s *LargeFilesService) enabled() bool {
	if s.Settings == nil {
		return false
	}
	return s.Settings.LoadSettings().LargeFilesEnabled
}

// SelectFolder 打开原生目录选择器，返回所选目录（取消返回空串）。
func (s *LargeFilesService) SelectFolder() string {
	app := application.Get()
	if app == nil {
		return ""
	}
	path, err := app.Dialog.OpenFile().
		CanChooseDirectories(true).
		CanChooseFiles(false).
		CanCreateDirectories(true).
		SetTitle("选择扫描目录").
		PromptForSingleSelection()
	if err != nil || path == "" {
		return ""
	}
	return path
}

// Scan 在后台扫描 roots，结果通过 sysmaint:largefiles:* 事件推送，返回任务 ID。
// mode="quick" 使用 macOS Spotlight（可能遗漏未索引文件），其他值走完整遍历。
func (s *LargeFilesService) Scan(roots []string, minMB int, mode string) string {
	if !s.enabled() {
		return ""
	}
	s.scanMu.Lock()
	if s.scanner != nil {
		s.scanner.Cancel()
	}
	scanner := largefiles.New()
	s.scanner = scanner
	taskID := newTaskID()
	s.scanTaskID = taskID
	s.scanMu.Unlock()
	go s.runScan(scanner, taskID, roots, minBytesFromMB(minMB), mode == "quick")
	return taskID
}

// Filter 按新阈值内存重过滤（不重扫）。扫描不存在或已失效时返回空结果。
func (s *LargeFilesService) Filter(scanID string, minMB int) LargeFilesResultDTO {
	if !s.enabled() {
		return LargeFilesResultDTO{}
	}
	s.mu.Lock()
	sess, ok := s.sessions[scanID]
	s.mu.Unlock()
	if !ok || sess == nil {
		return LargeFilesResultDTO{}
	}
	if sess.scanner == nil {
		return s.filterCustomLarge(scanID, sess, minBytesFromMB(minMB))
	}
	res := sess.scanner.Filter(minBytesFromMB(minMB))
	return s.largeFilesResultDTO(scanID, res)
}

// filterCustomLarge re-filters the authoritative custom-rule entries without
// re-walking the filesystem (same semantics as Scanner.Filter).
func (s *LargeFilesService) filterCustomLarge(scanID string, sess *largeFilesSession, minBytes int64) LargeFilesResultDTO {
	entries := make([]LargeFileEntryDTO, 0, len(sess.customEntries))
	var total int64
	for _, e := range sess.customEntries {
		if e.Size < minBytes {
			continue
		}
		entries = append(entries, e)
		total += e.Size
	}
	return LargeFilesResultDTO{
		TaskID: scanID, Roots: sess.roots, ScannedAt: time.Now().UTC().Format(time.RFC3339),
		MinBytes: minBytes, TotalBytes: total, TotalCount: len(entries),
		ReturnedCount: len(entries), Entries: entries,
	}
}

// Cancel 取消当前扫描。
func (s *LargeFilesService) Cancel() bool {
	s.scanMu.Lock()
	defer s.scanMu.Unlock()
	if s.scanner == nil {
		return false
	}
	s.scanner.Cancel()
	return true
}

func (s *LargeFilesService) runScan(scanner *largefiles.Scanner, taskID string, roots []string, minBytes int64, quick bool) {
	s.emitLarge("sysmaint:largefiles:start", FileCleanProgressDTO{TaskID: taskID, Stage: "analyzing"})
	protected := newSkillsPolicy().Check
	onProgress := func(p largefiles.Progress) {
		s.emitLarge("sysmaint:largefiles:progress", FileCleanProgressDTO{
			TaskID:       taskID,
			Stage:        p.Stage,
			CurrentPath:  p.CurrentPath,
			FilesScanned: p.ItemsScanned,
			BytesScanned: p.BytesScanned,
			FoundItems:   p.FoundItems,
			FoundBytes:   p.FoundBytes,
			ElapsedMs:    p.ElapsedMs,
		})
	}
	var res largefiles.Result
	var err error
	if quick {
		res, err = scanner.ScanSpotlight(s.ctx, roots, minBytes, largefiles.Exclusions{}, protected, onProgress)
	} else {
		res, err = scanner.Scan(s.ctx, roots, minBytes, largefiles.Exclusions{}, protected, onProgress)
	}
	// 会话候选取下限层的全部 retained（结果层可能被用户阈值过滤掉）。
	sizes := map[string]int64{}
	identities := map[string]identity.FileIdentity{}
	for _, e := range scanner.Filter(largefiles.CandidateFloorBytes).Entries {
		sizes[e.Path] = e.Size
		identities[e.Path] = e.Identity
	}
	if err != nil {
		s.emitLarge("sysmaint:largefiles:error", FileCleanProgressDTO{TaskID: taskID, Error: scanErrorText(err)})
		s.scanMu.Lock()
		if s.scanTaskID == taskID {
			s.scanner, s.scanTaskID = nil, ""
		}
		s.scanMu.Unlock()
		return
	}
	dto := s.largeFilesResultDTO(taskID, res)
	s.storeSession(taskID, scanner, sizes, identities, res.Roots)
	s.emitLarge("sysmaint:largefiles:done", dto)
	s.scanMu.Lock()
	if s.scanTaskID == taskID {
		s.scanner, s.scanTaskID = nil, ""
	}
	s.scanMu.Unlock()
}

// storeSession 记录扫描会话（上限 8 个，FIFO 淘汰最旧）。
func (s *LargeFilesService) storeSession(taskID string, scanner *largefiles.Scanner, sizes map[string]int64, identities map[string]identity.FileIdentity, roots []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessions[taskID] = &largeFilesSession{taskID: taskID, scanner: scanner, sizes: sizes, identities: identities, roots: roots}
	s.order = append(s.order, taskID)
	for len(s.order) > 8 {
		oldest := s.order[0]
		s.order = s.order[1:]
		delete(s.sessions, oldest)
	}
}

func (s *LargeFilesService) session(scanID string) *largeFilesSession {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sessions[scanID]
}

func (s *LargeFilesService) largeFilesResultDTO(taskID string, res largefiles.Result) LargeFilesResultDTO {
	entries := make([]LargeFileEntryDTO, len(res.Entries))
	for i, e := range res.Entries {
		entries[i] = LargeFileEntryDTO{Name: e.Name, Path: e.Path, ParentPath: e.ParentPath, Size: e.Size, Modified: e.Modified}
	}
	return LargeFilesResultDTO{
		TaskID:        taskID,
		Roots:         res.Roots,
		ScannedAt:     res.ScannedAt,
		MinBytes:      res.MinBytes,
		TotalBytes:    res.TotalBytes,
		TotalCount:    res.TotalCount,
		ReturnedCount: res.ReturnedCount,
		Truncated:     res.Truncated,
		SkippedCount:  res.SkippedCount,
		Entries:       entries,
	}
}

// Delete 把选中的大文件移入回收站。路径必须在扫描会话内且大小未变，
// 否则跳过（对齐 uninstall 的清单校验语义）。
func (s *LargeFilesService) Delete(scanID string, paths []string) FileCleanResultDTO {
	result := FileCleanResultDTO{TaskID: newTaskID(), Items: []FileCleanItemDTO{}}
	if !s.enabled() {
		result.Items = append(result.Items, FileCleanItemDTO{Status: "failed", Note: "大文件清理未启用"})
		result.FailedCount++
		return result
	}
	sess := s.session(scanID)
	if sess == nil {
		result.Items = append(result.Items, FileCleanItemDTO{Status: "failed", Note: "扫描会话已失效，请重新扫描"})
		result.FailedCount++
		return result
	}
	// 会话内 + 大小未变 + 非受保护，三重校验（fail-closed）。
	protected := newSkillsPolicy().Check
	var cands []scan.Candidate
	seen := map[string]bool{}
	for _, p := range paths {
		if seen[p] {
			continue
		}
		seen[p] = true
		size, ok := sess.sizes[p]
		if !ok {
			result.SkippedCount++
			result.Items = append(result.Items, FileCleanItemDTO{Path: p, Status: "skipped", Note: "路径不在扫描结果中"})
			continue
		}
		snap, ok := sess.identities[p]
		if !ok {
			result.SkippedCount++
			result.Items = append(result.Items, FileCleanItemDTO{Path: p, Status: "skipped", Note: "路径缺少扫描身份快照，请重新扫描"})
			continue
		}
		if err := identity.Verify(p, snap); err != nil {
			result.SkippedCount++
			result.Items = append(result.Items, FileCleanItemDTO{Path: p, Status: "skipped", Note: "文件已变化，请重新扫描"})
			continue
		}
		if err := protected(p); err != nil {
			result.SkippedCount++
			result.Items = append(result.Items, FileCleanItemDTO{Path: p, Status: "skipped", Note: "受保护的路径已跳过"})
			continue
		}
		cands = append(cands, largeFileCandidate(p, size, snap))
	}
	if len(cands) == 0 {
		return result
	}
	out, all := fileCleanDelete(s.ctx, s.executor, cands)
	s.mu.Lock()
	s.taskRuns[out.TaskID] = all
	if out.Undoable {
		_ = saveFileCleanUndo("largefiles", out.TaskID, all)
		// 会话对账：删除成功的路径移出会话，防止重复删除。
		for _, it := range out.Items {
			if it.Status == "deleted" {
				delete(sess.sizes, it.Path)
			}
		}
	}
	fileCleanRecord(&s.history, "largefiles", out)
	s.mu.Unlock()
	return out
}

// Undo 从回收站还原一次删除（与 skills/uninstall 同款）。
func (s *LargeFilesService) Undo(taskID string) bool {
	s.mu.Lock()
	results, ok := s.taskRuns[taskID]
	s.mu.Unlock()
	if !ok {
		results, _ = loadFileCleanUndo("largefiles", taskID)
		if len(results) == 0 {
			return false
		}
	}
	rep := s.executor.Undo(results)
	ok = rep != nil && len(rep.Failed) == 0
	if ok {
		discardFileCleanUndo("largefiles", taskID)
		s.mu.Lock()
		for i := range s.history {
			if s.history[i].ID == taskID {
				s.history[i].Undoable = false
				s.history[i].DeletedCount = 0
				s.history[i].ReclaimedBytes = 0
			}
		}
		_ = saveFileCleanHistory("largefiles", s.history)
		s.mu.Unlock()
	}
	return ok
}

// History 返回大文件清理记录，供统一历史页展示。
func (s *LargeFilesService) History() []HistoryDTO {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]HistoryDTO, len(s.history))
	copy(out, s.history)
	return out
}

// ClearHistory 清空大文件清理历史（内存 + 持久化文件），供「空间变化历史」的清空入口。
func (s *LargeFilesService) ClearHistory() {
	s.mu.Lock()
	s.history = nil
	s.mu.Unlock()
	_ = saveFileCleanHistory("largefiles", nil)
}

func (s *LargeFilesService) emitLarge(name string, payload interface{}) {
	app := application.Get()
	if app != nil && s.ctx != nil {
		_ = app.Event.Emit(name, payload)
	}
}

// minBytesFromMB 换算阈值并兜底默认值（与设置默认 100MB 一致）。
func minBytesFromMB(minMB int) int64 {
	if minMB <= 0 {
		minMB = 100
	}
	return int64(minMB) << 20
}

// scanErrorText 把扫描错误转成用户文案（取消是用户主动行为，不算失败）。
func scanErrorText(err error) string {
	if err == nil {
		return ""
	}
	if err == context.Canceled {
		return "扫描已取消"
	}
	if err.Error() == "scan canceled" {
		return "扫描已取消"
	}
	return err.Error()
}
