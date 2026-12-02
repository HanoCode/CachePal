package services

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sync"
	"time"

	"github.com/HanoCode/CachePal/internal/core/sysmaint/optimization"
)

type SystemOptimizationItemDTO struct {
	ID                string `json:"id"`
	Category          string `json:"category"`
	Risk              string `json:"risk"`
	Name              string `json:"name"`
	Description       string `json:"description"`
	Optimized         bool   `json:"optimized"`
	Available         bool   `json:"available"`
	RequiresRestart   bool   `json:"requiresRestart"`
	RequiresElevation bool   `json:"requiresElevation"`
}

type SystemOptimizationCatalogDTO struct {
	ScanID    string                      `json:"scanId"`
	Platform  string                      `json:"platform"`
	ScannedAt int64                       `json:"scannedAt"`
	Cancelled bool                        `json:"cancelled,omitempty"` // 用户中断；结果须丢弃
	Items     []SystemOptimizationItemDTO `json:"items"`
}

type SystemOptimizationChangeDTO struct {
	ID     string `json:"id"`
	Target string `json:"target"`
}
type SystemOptimizationPlanDTO struct {
	PlanID    string                        `json:"planId"`
	ScanID    string                        `json:"scanId"`
	Items     []SystemOptimizationChangeDTO `json:"items"`
	ExpiresAt int64                         `json:"expiresAt"`
}
type SystemOptimizationResultItemDTO struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}
type SystemOptimizationResultDTO struct {
	PlanID  string                            `json:"planId"`
	Changed int                               `json:"changed"`
	Failed  int                               `json:"failed"`
	Items   []SystemOptimizationResultItemDTO `json:"items"`
	Catalog SystemOptimizationCatalogDTO      `json:"catalog"`
}

type SystemOptimizationPresetDTO struct {
	Mode string   `json:"mode"`
	IDs  []string `json:"ids"`
}

type optimizationPlan struct {
	plan    SystemOptimizationPlanDTO
	items   []SystemOptimizationChangeDTO
	catalog SystemOptimizationCatalogDTO
}

type SystemOptimizationService struct {
	Settings  *SettingsService
	mu        sync.Mutex
	catalog   SystemOptimizationCatalogDTO
	lastItems []optimization.Item
	plans     map[string]optimizationPlan

	cancelMu   sync.Mutex
	scanCancel context.CancelFunc
}

// CancelScan 中断当前系统优化扫描（无扫描在跑时返回 false）。
func (s *SystemOptimizationService) CancelScan() bool {
	s.cancelMu.Lock()
	defer s.cancelMu.Unlock()
	if s.scanCancel == nil {
		return false
	}
	s.scanCancel()
	return true
}

func (s *SystemOptimizationService) Scan() SystemOptimizationCatalogDTO {
	ctx, cancel := context.WithCancel(context.Background())
	s.cancelMu.Lock()
	s.scanCancel = cancel
	s.cancelMu.Unlock()
	defer func() {
		cancel()
		s.cancelMu.Lock()
		s.scanCancel = nil
		s.cancelMu.Unlock()
	}()

	s.mu.Lock()
	defer s.mu.Unlock()
	items, err := optimization.Scan(ctx)
	// 用户中断：丢弃结果，不更新 catalog / lastItems（后续 Prepare 仍按上次扫描校验）。
	if ctx.Err() != nil {
		return SystemOptimizationCatalogDTO{Cancelled: true}
	}
	if err != nil {
		items = nil
	}
	s.lastItems = items
	out := SystemOptimizationCatalogDTO{ScanID: randomID("optimization-scan"), Platform: optimization.Platform(), ScannedAt: time.Now().UnixMilli(), Items: make([]SystemOptimizationItemDTO, 0, len(items))}
	for _, item := range items {
		out.Items = append(out.Items, SystemOptimizationItemDTO{ID: item.ID, Category: string(item.Category), Risk: string(item.Risk), Name: item.Name, Description: item.Description, Optimized: item.Optimized, Available: item.Available, RequiresRestart: item.RequiresRestart, RequiresElevation: item.RequiresElevation})
	}
	s.catalog = out
	return out
}

// Preset 返回方案对应的期望状态（已优化项 ∪ 方案推荐项，只增不减）。
// scanID 过期或方案未知时返回空列表，由前端维持当前草稿（fail-closed）。
func (s *SystemOptimizationService) Preset(scanID string, mode string) SystemOptimizationPresetDTO {
	s.mu.Lock()
	defer s.mu.Unlock()
	if scanID != s.catalog.ScanID || !optimization.IsPreset(mode) {
		return SystemOptimizationPresetDTO{Mode: mode, IDs: []string{}}
	}
	ids := optimization.PresetDraft(s.lastItems, optimization.Preset(mode))
	return SystemOptimizationPresetDTO{Mode: mode, IDs: append([]string{}, ids...)}
}

func (s *SystemOptimizationService) Prepare(scanID string, changes []SystemOptimizationChangeDTO) SystemOptimizationPlanDTO {
	s.mu.Lock()
	defer s.mu.Unlock()
	plan := SystemOptimizationPlanDTO{PlanID: randomID("optimization-plan"), ScanID: scanID, ExpiresAt: time.Now().Add(2 * time.Minute).UnixMilli(), Items: make([]SystemOptimizationChangeDTO, 0, len(changes))}
	if scanID != s.catalog.ScanID {
		return plan
	}
	valid := make(map[string]bool, len(s.catalog.Items))
	for _, item := range s.catalog.Items {
		valid[item.ID] = item.Available
	}
	for _, change := range changes {
		if valid[change.ID] && (change.Target == string(optimization.Optimized) || change.Target == string(optimization.Default)) {
			plan.Items = append(plan.Items, change)
		}
	}
	if s.plans == nil {
		s.plans = make(map[string]optimizationPlan)
	}
	s.plans[plan.PlanID] = optimizationPlan{plan: plan, items: plan.Items, catalog: s.catalog}
	return plan
}

func (s *SystemOptimizationService) Execute(planID string) SystemOptimizationResultDTO {
	s.mu.Lock()
	stored, ok := s.plans[planID]
	s.mu.Unlock()
	result := SystemOptimizationResultDTO{PlanID: planID, Items: []SystemOptimizationResultItemDTO{}}
	if !ok || stored.plan.ExpiresAt < time.Now().UnixMilli() {
		result.Failed = 1
		result.Items = append(result.Items, SystemOptimizationResultItemDTO{Status: "failed", Error: "变更计划已过期，请重新扫描"})
		result.Catalog = s.Scan()
		return result
	}
	for _, change := range stored.items {
		item := SystemOptimizationResultItemDTO{ID: change.ID, Status: "changed"}
		if err := optimization.Apply(context.Background(), change.ID, optimization.Target(change.Target)); err != nil {
			item.Status = "failed"
			item.Error = err.Error()
			result.Failed++
		} else {
			result.Changed++
		}
		result.Items = append(result.Items, item)
	}
	result.Catalog = s.Scan()
	return result
}

func randomID(prefix string) string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%s-%d", prefix, time.Now().UnixNano())
	}
	return prefix + "-" + hex.EncodeToString(b[:])
}
