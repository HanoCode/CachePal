package services

import (
	"context"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/HanoCode/CachePal/internal/core/clean"
	"github.com/HanoCode/CachePal/internal/core/duplicates"
	"github.com/HanoCode/CachePal/internal/core/identity"
	"github.com/HanoCode/CachePal/internal/core/scan"
	"github.com/HanoCode/CachePal/internal/core/trash"
)

// dupGroupsPageSize 是 Scan 返回与 GetGroups 的默认页大小。
const dupGroupsPageSize = 200

// DuplicatesService 提供重复文件清理（系统维护模块）。扫描只读；删除复用
// clean 管线（safety gate → TOCTOU 身份复核 → 回收站），回收站不可用整体拒绝。
//
// 服务端强制「每组至少保留一个副本」（core 的 ValidateDeletion），受保护
// 文件（Policy=protected）一律拒绝删除。
type DuplicatesService struct {
	ctx           context.Context
	Settings      *SettingsService
	CustomCleanup *CustomCleanupService

	mu       sync.Mutex
	executor clean.Executor
	history  []HistoryDTO
	taskRuns map[string][]clean.Result

	// 会话保存完整分组报告（上限 8 个，FIFO 淘汰），GetGroups 分页取余。
	sessions map[string]*duplicates.Report
	order    []string

	scanMu     sync.Mutex
	scanner    *duplicates.Scanner
	scanTaskID string
}

var _ interface {
	ServiceStartup(context.Context, application.ServiceOptions) error
} = (*DuplicatesService)(nil)

// ServiceStartup 装配删除底座（与 skills/uninstall 同款构造）。
func (s *DuplicatesService) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	s.ctx = ctx
	s.executor = clean.NewLocal(newSkillsPolicy(), trash.New())
	s.taskRuns = map[string][]clean.Result{}
	s.history = loadFileCleanHistory("duplicates")
	s.sessions = map[string]*duplicates.Report{}
	return nil
}

// enabled 报告功能开关（fail-closed）。
func (s *DuplicatesService) enabled() bool {
	if s.Settings == nil {
		return false
	}
	return s.Settings.LoadSettings().DuplicateFilesEnabled
}

// SelectFolder 打开原生目录选择器，返回所选目录（取消返回空串）。
func (s *DuplicatesService) SelectFolder() string {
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

// Scan 在后台执行重复检测管线，结果通过 sysmaint:duplicates:* 事件推送，
// 返回任务 ID。minKB <= 0 时回落到设置默认值。
func (s *DuplicatesService) Scan(locations []string, minKB int) string {
	if !s.enabled() {
		return ""
	}
	s.scanMu.Lock()
	if s.scanner != nil {
		s.scanner.Cancel()
	}
	scanner := duplicates.New()
	s.scanner = scanner
	taskID := newTaskID()
	s.scanTaskID = taskID
	s.scanMu.Unlock()
	go s.runScan(scanner, taskID, locations, minBytesFromKB(minKB))
	return taskID
}

// GetGroups 分页返回扫描会话中的分组（首页随 done 事件下发）。
func (s *DuplicatesService) GetGroups(scanID string, offset, limit int) DupGroupsPageDTO {
	if !s.enabled() {
		return DupGroupsPageDTO{Groups: []DupGroupDTO{}}
	}
	s.mu.Lock()
	report, ok := s.sessions[scanID]
	s.mu.Unlock()
	if !ok || report == nil {
		return DupGroupsPageDTO{TaskID: scanID, Offset: offset, Groups: []DupGroupDTO{}}
	}
	if limit <= 0 {
		limit = dupGroupsPageSize
	}
	if offset < 0 {
		offset = 0
	}
	page := DupGroupsPageDTO{
		TaskID: scanID,
		Offset: offset,
		Total:  len(report.Groups),
		Groups: []DupGroupDTO{},
	}
	end := offset + limit
	for i := offset; i < end && i < len(report.Groups); i++ {
		page.Groups = append(page.Groups, dupGroupDTO(report.Groups[i]))
	}
	return page
}

// Cancel 取消当前扫描。
func (s *DuplicatesService) Cancel() bool {
	s.scanMu.Lock()
	defer s.scanMu.Unlock()
	if s.scanner == nil {
		return false
	}
	s.scanner.Cancel()
	return true
}

func (s *DuplicatesService) runScan(scanner *duplicates.Scanner, taskID string, locations []string, minBytes int64) {
	s.emitDup("sysmaint:duplicates:start", FileCleanProgressDTO{TaskID: taskID, Stage: "analyzing"})
	protected := newSkillsPolicy().Check
	report, err := scanner.Scan(s.ctx, locations, minBytes, duplicates.Exclusions{}, protected, func(p duplicates.Progress) {
		s.emitDup("sysmaint:duplicates:progress", FileCleanProgressDTO{
			TaskID:       taskID,
			Stage:        p.Stage,
			CurrentPath:  p.CurrentPath,
			FilesScanned: p.FilesScanned,
			BytesScanned: p.BytesScanned,
			HashedFiles:  p.HashedFiles,
			ElapsedMs:    p.ElapsedMs,
		})
	})
	if err != nil {
		s.emitDup("sysmaint:duplicates:error", FileCleanProgressDTO{TaskID: taskID, Error: scanErrorText(err)})
		s.scanMu.Lock()
		if s.scanTaskID == taskID {
			s.scanner, s.scanTaskID = nil, ""
		}
		s.scanMu.Unlock()
		return
	}
	dto := s.duplicatesResultDTO(taskID, &report, 0, dupGroupsPageSize)
	s.mu.Lock()
	s.sessions[taskID] = &report
	s.order = append(s.order, taskID)
	for len(s.order) > 8 {
		oldest := s.order[0]
		s.order = s.order[1:]
		delete(s.sessions, oldest)
	}
	s.mu.Unlock()
	s.emitDup("sysmaint:duplicates:done", dto)
	s.scanMu.Lock()
	if s.scanTaskID == taskID {
		s.scanner, s.scanTaskID = nil, ""
	}
	s.scanMu.Unlock()
}

func (s *DuplicatesService) session(scanID string) *duplicates.Report {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sessions[scanID]
}

func (s *DuplicatesService) duplicatesResultDTO(taskID string, report *duplicates.Report, offset, limit int) DuplicatesResultDTO {
	if limit <= 0 {
		limit = dupGroupsPageSize
	}
	groups := []DupGroupDTO{}
	end := offset + limit
	for i := offset; i < end && i < len(report.Groups); i++ {
		groups = append(groups, dupGroupDTO(report.Groups[i]))
	}
	return DuplicatesResultDTO{
		TaskID:       taskID,
		Locations:    report.Locations,
		MinBytes:     report.MinBytes,
		ScannedAt:    report.ScannedAt,
		FilesScanned: report.FilesScanned,
		SkippedCount: report.SkippedCount,
		Degraded:     report.Degraded,
		TotalReclaim: report.TotalReclaim,
		GroupCount:   len(report.Groups),
		Groups:       groups,
	}
}

func dupGroupDTO(g duplicates.Group) DupGroupDTO {
	members := make([]DupEntryDTO, len(g.Members))
	for i, m := range g.Members {
		members[i] = DupEntryDTO{
			Path:       m.Path,
			Name:       m.Name,
			ParentPath: m.ParentPath,
			Size:       m.Size,
			Modified:   m.Modified,
			Policy:     m.Policy,
		}
	}
	return DupGroupDTO{
		ID:           g.ID,
		SHA256:       g.SHA256,
		BytesPerFile: g.BytesPerFile,
		ReclaimBytes: g.ReclaimBytes,
		SharedHint:   g.SharedHint,
		Note:         g.Note,
		Members:      members,
	}
}

// Delete 把选中的副本移入回收站。先过 core 的 ValidateDeletion（每组至少
// 保留一个副本、受保护拒绝、大小未变），任一违反整批拒绝（fail-closed）。
func (s *DuplicatesService) Delete(scanID string, paths []string) FileCleanResultDTO {
	result := FileCleanResultDTO{TaskID: newTaskID(), Items: []FileCleanItemDTO{}}
	if !s.enabled() {
		result.Items = append(result.Items, FileCleanItemDTO{Status: "failed", Note: "重复文件清理未启用"})
		result.FailedCount++
		return result
	}
	report := s.session(scanID)
	if report == nil {
		result.Items = append(result.Items, FileCleanItemDTO{Status: "failed", Note: "扫描会话已失效，请重新扫描"})
		result.FailedCount++
		return result
	}
	valid, err := report.ValidateDeletion(paths)
	if err != nil {
		result.Items = append(result.Items, FileCleanItemDTO{Status: "failed", Note: err.Error()})
		result.FailedCount++
		return result
	}
	if len(valid) == 0 {
		result.Items = append(result.Items, FileCleanItemDTO{Status: "failed", Note: "未选择任何副本"})
		result.FailedCount++
		return result
	}
	var cands []scan.Candidate
	for _, p := range valid {
		var member *duplicates.Member
		for gi := range report.Groups {
			for mi := range report.Groups[gi].Members {
				if report.Groups[gi].Members[mi].Path == p {
					member = &report.Groups[gi].Members[mi]
					break
				}
			}
			if member != nil {
				break
			}
		}
		if member == nil {
			result.SkippedCount++
			result.Items = append(result.Items, FileCleanItemDTO{Path: p, Status: "skipped", Note: "路径不在扫描结果中"})
			continue
		}
		if err := identity.Verify(p, member.Identity); err != nil {
			result.SkippedCount++
			result.Items = append(result.Items, FileCleanItemDTO{Path: p, Status: "skipped", Note: "文件已变化，请重新扫描"})
			continue
		}
		cands = append(cands, dupCopyCandidate(p, member.Size, member.Identity))
	}
	if len(cands) == 0 {
		return result
	}
	out, all := fileCleanDelete(s.ctx, s.executor, cands)
	s.mu.Lock()
	s.taskRuns[out.TaskID] = all
	if out.Undoable {
		_ = saveFileCleanUndo("duplicates", out.TaskID, all)
		// 会话对账：删除成功的副本移出报告，保证 ValidateDeletion 的
		// 「保留一个」判断随删除推进。
		removeDeletedFromReport(report, out.Items)
	}
	fileCleanRecord(&s.history, "duplicates", out)
	s.mu.Unlock()
	return out
}

// removeDeletedFromReport 把已删除的成员从会话报告中移除；成员数 <2 的组
// 整组丢弃（mangodisk synchronize_removed_paths 语义）。
func removeDeletedFromReport(report *duplicates.Report, items []FileCleanItemDTO) {
	deleted := map[string]bool{}
	for _, it := range items {
		if it.Status == "deleted" {
			deleted[it.Path] = true
		}
	}
	if len(deleted) == 0 {
		return
	}
	kept := report.Groups[:0]
	for _, g := range report.Groups {
		members := g.Members[:0]
		for _, m := range g.Members {
			if !deleted[m.Path] {
				members = append(members, m)
			}
		}
		if len(members) < 2 {
			report.TotalReclaim -= g.ReclaimBytes
			if report.TotalReclaim < 0 {
				report.TotalReclaim = 0
			}
			continue
		}
		g.Members = members
		kept = append(kept, g)
	}
	report.Groups = kept
}

// Undo 从回收站还原一次删除（与 skills/uninstall 同款）。
func (s *DuplicatesService) Undo(taskID string) bool {
	s.mu.Lock()
	results, ok := s.taskRuns[taskID]
	s.mu.Unlock()
	if !ok {
		results, _ = loadFileCleanUndo("duplicates", taskID)
		if len(results) == 0 {
			return false
		}
	}
	rep := s.executor.Undo(results)
	ok = rep != nil && len(rep.Failed) == 0
	if ok {
		discardFileCleanUndo("duplicates", taskID)
		s.mu.Lock()
		for i := range s.history {
			if s.history[i].ID == taskID {
				s.history[i].Undoable = false
				s.history[i].DeletedCount = 0
				s.history[i].ReclaimedBytes = 0
			}
		}
		_ = saveFileCleanHistory("duplicates", s.history)
		s.mu.Unlock()
	}
	return ok
}

// History 返回重复文件清理记录，供统一历史页展示。
func (s *DuplicatesService) History() []HistoryDTO {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]HistoryDTO, len(s.history))
	copy(out, s.history)
	return out
}

// ClearHistory 清空重复文件清理历史（内存 + 持久化文件），供「空间变化历史」的清空入口。
func (s *DuplicatesService) ClearHistory() {
	s.mu.Lock()
	s.history = nil
	s.mu.Unlock()
	_ = saveFileCleanHistory("duplicates", nil)
}

func (s *DuplicatesService) emitDup(name string, payload interface{}) {
	app := application.Get()
	if app != nil && s.ctx != nil {
		_ = app.Event.Emit(name, payload)
	}
}

// minBytesFromKB 换算阈值并兜底默认值（与设置默认 200KB 一致）。
func minBytesFromKB(minKB int) int64 {
	if minKB <= 0 {
		minKB = 200
	}
	return int64(minKB) << 10
}
