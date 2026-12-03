package services

import (
	"context"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/HanoCode/CachePal/internal/core/clean"
	"github.com/HanoCode/CachePal/internal/core/identity"
	"github.com/HanoCode/CachePal/internal/core/installer"
	"github.com/HanoCode/CachePal/internal/core/rule"
	"github.com/HanoCode/CachePal/internal/core/safety"
	"github.com/HanoCode/CachePal/internal/core/scan"
	"github.com/HanoCode/CachePal/internal/core/trash"
)

// InstallerItemDTO 是一条安装包。
type InstallerItemDTO struct {
	Name     string `json:"name"`
	Path     string `json:"path"`
	Size     int64  `json:"size"`
	Modified string `json:"modified"`
	Source   string `json:"source"`
	Kind     string `json:"kind"`
}

// InstallerResultDTO 是一次安装包扫描结果。
type InstallerResultDTO struct {
	TaskID     string             `json:"taskId"`
	Roots      []string           `json:"roots"`
	Items      []InstallerItemDTO `json:"items"`
	TotalBytes int64              `json:"totalBytes"`
	ScannedAt  string             `json:"scannedAt"`
	Errors     []string           `json:"errors,omitempty"`
}

// InstallerService 提供安装包查找与清理。扫描只读，删除走 clean 管线进回收站，
// 回收站不可用整体拒绝；所有路径必须来自本次扫描会话。
type InstallerService struct {
	ctx      context.Context
	Settings *SettingsService

	mu       sync.Mutex
	executor clean.Executor
	history  []HistoryDTO
	taskRuns map[string][]clean.Result
	sessions map[string]map[string]installer.Item // scanID -> path -> item
}

var _ interface {
	ServiceStartup(context.Context, application.ServiceOptions) error
} = (*InstallerService)(nil)

func (s *InstallerService) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	s.ctx = ctx
	s.executor = clean.NewLocal(newInstallerPolicy(), trash.New())
	s.taskRuns = map[string][]clean.Result{}
	s.sessions = map[string]map[string]installer.Item{}
	s.history = loadFileCleanHistory("installer")
	return nil
}

// enabled Fail-closed：设置缺失时视为关闭。
func (s *InstallerService) enabled() bool {
	if s.Settings == nil {
		return false
	}
	return s.Settings.LoadSettings().InstallerEnabled
}

// newInstallerPolicy 构造安装包清理专用策略。安装包默认扫描 Downloads/Desktop，
// 通用策略把这些用户目录列为红线会导致扫描结果恒为空；这里允许扫描用户目录，
// 但仍拒绝系统/云盘/凭证路径并禁用符号链接，删除同样经回收站可撤销。
func newInstallerPolicy() *safety.Policy {
	reg, err := rule.LoadBuiltin()
	paths := currentProtectedPaths()
	if err != nil {
		return safety.NewPolicyAllowUserDirs(homeDir(), nil, paths, nil, false)
	}
	return safety.NewPolicyAllowUserDirs(homeDir(), reg.Protected, paths, nil, false)
}

// DefaultRoots 返回当前平台默认扫描目录。
func (s *InstallerService) DefaultRoots() []string {
	return installer.DefaultRoots("")
}

// SelectFolder 打开目录选择器（复用系统对话框）。
func (s *InstallerService) SelectFolder() string {
	app := application.Get()
	if app == nil {
		return ""
	}
	path, err := app.Dialog.OpenFile().CanChooseDirectories(true).CanChooseFiles(false).
		SetTitle("选择安装包扫描目录").PromptForSingleSelection()
	if err != nil {
		return ""
	}
	return path
}

// Scan 同步扫描给定目录；roots 为空时使用平台默认位置。
func (s *InstallerService) Scan(roots []string) InstallerResultDTO {
	if !s.enabled() {
		return InstallerResultDTO{Items: []InstallerItemDTO{}}
	}
	if len(roots) == 0 {
		roots = installer.DefaultRoots("")
	}
	res, err := installer.Scan(s.ctx, roots, newInstallerPolicy().Check)
	if err != nil {
		return InstallerResultDTO{Items: []InstallerItemDTO{}, Errors: []string{err.Error()}}
	}
	taskID := newTaskID()
	items := make([]InstallerItemDTO, 0, len(res.Items))
	byPath := make(map[string]installer.Item, len(res.Items))
	for _, it := range res.Items {
		items = append(items, InstallerItemDTO{Name: it.Name, Path: it.Path, Size: it.Size, Modified: it.Modified, Source: it.Source, Kind: it.Kind})
		byPath[it.Path] = it
	}
	s.mu.Lock()
	s.sessions[taskID] = byPath
	if len(s.sessions) > 8 {
		for k := range s.sessions {
			if len(s.sessions) <= 8 {
				break
			}
			delete(s.sessions, k)
		}
	}
	s.mu.Unlock()
	return InstallerResultDTO{TaskID: taskID, Roots: res.Roots, Items: items, TotalBytes: res.TotalBytes, ScannedAt: res.ScannedAt, Errors: res.Errors}
}

// Delete 把选中安装包移入回收站。路径必须来自会话且未变化。
func (s *InstallerService) Delete(scanID string, paths []string) FileCleanResultDTO {
	result := FileCleanResultDTO{TaskID: newTaskID(), Items: []FileCleanItemDTO{}}
	if !s.enabled() {
		result.Items = append(result.Items, FileCleanItemDTO{Status: "failed", Note: "安装包清理未启用"})
		result.FailedCount++
		return result
	}
	s.mu.Lock()
	items, ok := s.sessions[scanID]
	s.mu.Unlock()
	if !ok {
		result.Items = append(result.Items, FileCleanItemDTO{Status: "failed", Note: "扫描会话失效，请重新扫描"})
		result.FailedCount++
		return result
	}
	protected := newInstallerPolicy().Check
	seen := map[string]bool{}
	var cands []scan.Candidate
	for _, p := range paths {
		if seen[p] {
			continue
		}
		seen[p] = true
		it, exists := items[p]
		if !exists {
			result.SkippedCount++
			result.Items = append(result.Items, FileCleanItemDTO{Path: p, Status: "skipped", Note: "不在扫描结果中"})
			continue
		}
		snap := identity.Capture(p)
		if snap.IsZero() {
			result.SkippedCount++
			result.Items = append(result.Items, FileCleanItemDTO{Path: p, Status: "skipped", Note: "文件不存在，请重新扫描"})
			continue
		}
		if err := protected(p); err != nil {
			result.SkippedCount++
			result.Items = append(result.Items, FileCleanItemDTO{Path: p, Status: "skipped", Note: "受保护路径已跳过"})
			continue
		}
		cands = append(cands, installerCandidate(it, snap))
	}
	if len(cands) == 0 {
		return result
	}
	out, all := fileCleanDelete(s.ctx, s.executor, cands)
	s.mu.Lock()
	s.taskRuns[out.TaskID] = all
	if out.Undoable {
		_ = saveFileCleanUndo("installer", out.TaskID, all)
		for _, it := range out.Items {
			if it.Status == "deleted" {
				delete(items, it.Path)
			}
		}
	}
	fileCleanRecord(&s.history, "installer", out)
	s.mu.Unlock()
	return out
}

// Undo 从回收站还原一次删除。
func (s *InstallerService) Undo(taskID string) bool {
	s.mu.Lock()
	results, ok := s.taskRuns[taskID]
	s.mu.Unlock()
	if !ok {
		results, _ = loadFileCleanUndo("installer", taskID)
		if len(results) == 0 {
			return false
		}
	}
	rep := s.executor.Undo(results)
	if rep == nil || len(rep.Failed) > 0 {
		return false
	}
	discardFileCleanUndo("installer", taskID)
	s.mu.Lock()
	for i := range s.history {
		if s.history[i].ID == taskID {
			s.history[i].Undoable = false
			s.history[i].DeletedCount = 0
			s.history[i].ReclaimedBytes = 0
		}
	}
	_ = saveFileCleanHistory("installer", s.history)
	s.mu.Unlock()
	return true
}

// History 返回安装包清理记录。
func (s *InstallerService) History() []HistoryDTO {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]HistoryDTO, len(s.history))
	copy(out, s.history)
	return out
}

// Reveal 在系统文件管理器中显示安装包。
func (s *InstallerService) Reveal(path string) string {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", "-R", path)
	case "windows":
		cmd = exec.Command("explorer", "/select,", filepath.Clean(path))
	default:
		cmd = exec.Command("xdg-open", filepath.Dir(path))
	}
	if err := cmd.Start(); err != nil {
		return err.Error()
	}
	return ""
}

func (s *InstallerService) ClearHistory() {
	s.mu.Lock()
	s.history = nil
	s.mu.Unlock()
	_ = saveFileCleanHistory("installer", nil)
}

func installerCandidate(it installer.Item, snap identity.FileIdentity) scan.Candidate {
	name := filepath.Base(it.Path)
	return scan.Candidate{
		RuleID:      "installer:" + name,
		Name:        name,
		Risk:        "confirm",
		Kind:        "installer",
		Category:    "other",
		Paths:       []string{it.Path},
		SizeBytes:   it.Size,
		ItemCount:   1,
		Regenerable: true,
		Impact:      "安装包。删除后如需重装需重新下载；可从回收站还原",
		Identity:    []identity.FileIdentity{snap},
	}
}
