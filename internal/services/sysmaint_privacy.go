package services

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/HanoCode/CachePal/internal/core/clean"
	"github.com/HanoCode/CachePal/internal/core/rule"
	"github.com/HanoCode/CachePal/internal/core/safety"
	"github.com/HanoCode/CachePal/internal/core/sysmaint/privacy"
	"github.com/HanoCode/CachePal/internal/core/trash"
)

// PrivacyService 把 privacy core 接到 UI。
//
// 只做参数校验、组合 core、DTO 映射。对象边界、确认 token、回收站闸门、
// Undo 全部在 core/privacy 与 core/clean 内，本文件不重写安全规则。
type PrivacyService struct {
	ctx      context.Context
	Settings *SettingsService

	mu     sync.Mutex
	engine *privacy.Engine

	// 每次扫描独立 ctx，CancelScan 只中断当前这次，不影响后续扫描。
	cancelMu   sync.Mutex
	scanCancel context.CancelFunc
}

// CancelScan 中断当前隐私扫描（无扫描在跑时返回 false）。
func (s *PrivacyService) CancelScan() bool {
	s.cancelMu.Lock()
	defer s.cancelMu.Unlock()
	if s.scanCancel == nil {
		return false
	}
	s.scanCancel()
	return true
}

var _ interface {
	ServiceStartup(context.Context, application.ServiceOptions) error
} = (*PrivacyService)(nil)

func (s *PrivacyService) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	s.ctx = ctx
	home := homeDir()
	if home == "" {
		return fmt.Errorf("privacy: 无法定位用户目录")
	}
	bin := trash.New()
	reg, err := rule.LoadBuiltin()
	var policy *safety.Policy
	if err != nil || reg == nil {
		policy = safety.NewDefaultPolicy(home)
	} else {
		policy = safety.NewPolicy(home, reg.Protected, nil, nil, false)
	}
	s.engine = privacy.NewEngine(clean.NewLocal(policy, bin), policy)
	s.engine.Bin = bin
	return nil
}

// ---- DTO（Wails 绑定使用具体命名类型，映射 core 结构） ----

type PrivacyItemDTO struct {
	ID                    string `json:"id"`
	App                   string `json:"app"`
	Category              string `json:"category"`
	Path                  string `json:"path"`
	SizeBytes             int64  `json:"sizeBytes"`
	FileCount             int    `json:"fileCount"`
	Consequence           string `json:"consequence"`
	Recovery              string `json:"recovery"`
	RequiresSecondConfirm bool   `json:"requiresSecondConfirm"`
	Risk                  string `json:"risk"`
	Excluded              string `json:"excluded,omitempty"`
	BlockedByPermission   bool   `json:"blockedByPermission,omitempty"`
}

type PrivacyScanDTO struct {
	ScanID      string                `json:"scanId"`
	Platform    string                `json:"platform"`
	GeneratedAt string                `json:"generatedAt"`
	Boundary    string                `json:"boundary"`
	Cancelled   bool                  `json:"cancelled,omitempty"` // 用户中断；结果须丢弃
	Exclusions  []string              `json:"exclusions"`
	Items       []PrivacyItemDTO      `json:"items"`
	Permission  *PrivacyPermissionDTO `json:"permission,omitempty"`
	Err         string                `json:"err,omitempty"`
}

// PrivacyPermissionDTO 给 UI 提供可点击的授权引导，而不是只显示一句通用错误。
type PrivacyPermissionDTO struct {
	Kind            string   `json:"kind"`
	Title           string   `json:"title"`
	Description     string   `json:"description"`
	Instructions    string   `json:"instructions"`
	CanOpenSettings bool     `json:"canOpenSettings"`
	AffectedPaths   []string `json:"affectedPaths,omitempty"`
	Detail          string   `json:"detail,omitempty"`
}

type PrivacyPlanItemDTO struct {
	ID                    string `json:"id"`
	App                   string `json:"app"`
	Category              string `json:"category"`
	Path                  string `json:"path"`
	SizeBytes             int64  `json:"sizeBytes"`
	FileCount             int    `json:"fileCount"`
	Consequence           string `json:"consequence"`
	RequiresSecondConfirm bool   `json:"requiresSecondConfirm"`
}

type PrivacyPlanDTO struct {
	PlanID    string               `json:"planId"`
	ScanID    string               `json:"scanId"`
	CreatedAt string               `json:"createdAt"`
	ExpiresAt string               `json:"expiresAt"`
	Items     []PrivacyPlanItemDTO `json:"items"`
	Digest    string               `json:"digest"`
	Boundary  string               `json:"boundary"`
	Err       string               `json:"err,omitempty"`
}

type PrivacyConfirmDTO struct {
	PlanID        string   `json:"planId"`
	Digest        string   `json:"digest"`
	ItemIDs       []string `json:"itemIds"`
	SecondConfirm bool     `json:"secondConfirm"`
	ConfirmedAt   string   `json:"confirmedAt"`
	Err           string   `json:"err,omitempty"`
}

type PrivacyResultItemDTO struct {
	ID     string `json:"id"`
	Path   string `json:"path"`
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
	Moved  int    `json:"moved"`
}

type PrivacyExecuteDTO struct {
	TaskID     string                 `json:"taskId"`
	PlanID     string                 `json:"planId"`
	TrashName  string                 `json:"trashName"`
	StartedAt  string                 `json:"startedAt"`
	FinishedAt string                 `json:"finishedAt"`
	Items      []PrivacyResultItemDTO `json:"items"`
	FreedBytes int64                  `json:"freedBytes"`
	Restorable bool                   `json:"restorable"`
	Err        string                 `json:"err,omitempty"`
}

type PrivacyUndoDTO struct {
	TaskID   string   `json:"taskId"`
	Restored []string `json:"restored"`
	Missing  []string `json:"missing"`
	Failed   []string `json:"failed"`
	Err      string   `json:"err,omitempty"`
}

func (s *PrivacyService) ready() error {
	if s.engine == nil {
		return fmt.Errorf("隐私清理尚未初始化")
	}
	return nil
}

func privacyPermissionDTO(p *privacy.PermissionIssue) *PrivacyPermissionDTO {
	if p == nil {
		return nil
	}
	return &PrivacyPermissionDTO{
		Kind:            p.Kind,
		Title:           p.Title,
		Description:     p.Description,
		Instructions:    p.Instructions,
		CanOpenSettings: p.CanOpenSettings,
		AffectedPaths:   append([]string(nil), p.AffectedPaths...),
		Detail:          p.Detail,
	}
}

// Scan 只读扫描；被排除项也返回（带 excluded 说明），不进入清理清单。
func (s *PrivacyService) Scan() PrivacyScanDTO {
	base := s.ctx
	if base == nil {
		base = context.Background()
	}
	ctx, cancel := context.WithCancel(base)
	s.cancelMu.Lock()
	s.scanCancel = cancel
	s.cancelMu.Unlock()
	defer func() {
		cancel()
		s.cancelMu.Lock()
		s.scanCancel = nil
		s.cancelMu.Unlock()
	}()

	out := PrivacyScanDTO{Exclusions: privacy.ExclusionList(), Items: []PrivacyItemDTO{}}
	if err := s.ready(); err != nil {
		out.Err = err.Error()
		return out
	}
	res, err := s.engine.Scan(ctx, homeDir())
	// 用户中断优先于扫描错误：丢弃结果，不更新扫描清单。
	if ctx.Err() != nil {
		return PrivacyScanDTO{Cancelled: true}
	}
	if err != nil {
		out.Err = err.Error()
		if privacy.IsPermissionError(err) {
			out.Permission = privacyPermissionDTO(privacy.NewPermissionIssue(nil, err.Error()))
		}
		return out
	}
	out.ScanID = res.ScanID
	out.Platform = res.Platform
	out.GeneratedAt = res.GeneratedAt.UTC().Format("2006-01-02T15:04:05Z")
	out.Boundary = res.Boundary
	out.Permission = privacyPermissionDTO(res.Permission)
	for _, it := range res.Items {
		out.Items = append(out.Items, PrivacyItemDTO{
			ID: it.ID, App: it.App, Category: string(it.Category), Path: it.Path,
			SizeBytes: it.SizeBytes, FileCount: it.FileCount,
			Consequence: it.Consequence, Recovery: it.Recovery,
			RequiresSecondConfirm: it.RequiresSecondConfirm,
			Risk:                  string(it.Risk), Excluded: it.Excluded,
			BlockedByPermission: it.BlockedByPermission,
		})
	}
	return out
}

// Prepare 生成结构化清单。ids 为空表示全部可清理项。
func (s *PrivacyService) Prepare(scanID string, ids []string) PrivacyPlanDTO {
	out := PrivacyPlanDTO{Items: []PrivacyPlanItemDTO{}}
	if err := s.ready(); err != nil {
		out.Err = err.Error()
		return out
	}
	p, err := s.engine.Prepare(scanID, ids)
	if err != nil {
		out.Err = err.Error()
		return out
	}
	out.PlanID = p.ID
	out.ScanID = p.ScanID
	out.CreatedAt = p.CreatedAt.UTC().Format("2006-01-02T15:04:05Z")
	out.ExpiresAt = p.ExpiresAt.UTC().Format("2006-01-02T15:04:05Z")
	out.Digest = p.Digest
	out.Boundary = p.Boundary
	for _, it := range p.Items {
		out.Items = append(out.Items, PrivacyPlanItemDTO{
			ID: it.ID, App: it.App, Category: string(it.Category), Path: it.Path,
			SizeBytes: it.SizeBytes, FileCount: it.FileCount,
			Consequence: it.Consequence, RequiresSecondConfirm: it.RequiresSecondConfirm,
		})
	}
	return out
}

// Confirm 显式确认清单子集。含 Cookies/站点数据时 secondConfirm 必须为 true。
func (s *PrivacyService) Confirm(planID string, itemIDs []string, secondConfirm bool) PrivacyConfirmDTO {
	out := PrivacyConfirmDTO{SecondConfirm: secondConfirm, ItemIDs: itemIDs}
	if err := s.ready(); err != nil {
		out.Err = err.Error()
		return out
	}
	c, err := s.engine.Confirm(planID, itemIDs, secondConfirm)
	if err != nil {
		out.Err = err.Error()
		return out
	}
	out.PlanID = c.PlanID
	out.Digest = c.Digest
	out.ItemIDs = c.ItemIDs
	out.ConfirmedAt = c.ConfirmedAt.UTC().Format("2006-01-02T15:04:05Z")
	return out
}

// Execute 只在有效确认下移动对象到回收站。
func (s *PrivacyService) Execute(c PrivacyConfirmDTO) PrivacyExecuteDTO {
	out := PrivacyExecuteDTO{Items: []PrivacyResultItemDTO{}}
	if err := s.ready(); err != nil {
		out.Err = err.Error()
		return out
	}
	if c.PlanID == "" || c.Digest == "" || len(c.ItemIDs) == 0 {
		out.Err = "缺少清单确认，请重新生成清单并确认"
		return out
	}
	ctx := s.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	res, err := s.engine.Execute(ctx, privacy.Confirmation{
		PlanID: c.PlanID, Digest: c.Digest, ItemIDs: c.ItemIDs,
		SecondConfirm: c.SecondConfirm,
		ConfirmedAt:   parseConfirmTime(c.ConfirmedAt),
	})
	if err != nil {
		out.Err = err.Error()
		return out
	}
	out.TaskID = res.TaskID
	out.PlanID = res.PlanID
	out.TrashName = res.TrashName
	out.StartedAt = res.StartedAt.UTC().Format("2006-01-02T15:04:05Z")
	out.FinishedAt = res.FinishedAt.UTC().Format("2006-01-02T15:04:05Z")
	out.FreedBytes = res.FreedBytes
	out.Restorable = res.Restorable
	for _, it := range res.Items {
		out.Items = append(out.Items, PrivacyResultItemDTO{
			ID: it.ID, Path: it.Path, Status: it.Status,
			Error: it.Error, Moved: it.Moved,
		})
	}
	return out
}

// Undo 从回收站恢复某次确认执行的全部对象。
func (s *PrivacyService) Undo(taskID string) PrivacyUndoDTO {
	out := PrivacyUndoDTO{TaskID: taskID, Restored: []string{}, Missing: []string{}, Failed: []string{}}
	if err := s.ready(); err != nil {
		out.Err = err.Error()
		return out
	}
	if taskID == "" || filepathBaseDiffers(taskID) {
		out.Err = "非法任务 ID"
		return out
	}
	rep, err := s.engine.Undo(taskID)
	if err != nil {
		out.Err = err.Error()
		return out
	}
	out.Restored = rep.Restored
	out.Missing = rep.Missing
	out.Failed = rep.Failed
	return out
}

// parseConfirmTime 宽松解析后端生成的确认时间；空值交给 core 判定为未确认。
func parseConfirmTime(v string) time.Time {
	if v == "" {
		return time.Time{}
	}
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return t
	}
	return time.Time{}
}

func filepathBaseDiffers(s string) bool {
	for _, r := range s {
		if r == '/' || r == '\\' || r == '.' {
			return true
		}
	}
	return false
}
