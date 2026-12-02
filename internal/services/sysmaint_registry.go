package services

import (
	"context"
	"sync"

	"github.com/HanoCode/CachePal/internal/core/sysmaint/regresidue"
)

// RegistryEntryDTO 直通 core.Entry。
type RegistryEntryDTO struct {
	Path           string   `json:"path"`
	Name           string   `json:"name"`
	AssociatedPath string   `json:"associatedPath"`
	Issue          string   `json:"issue"`
	RelatedPaths   []string `json:"relatedPaths,omitempty"`
}

// RegistryScanDTO 扫描响应；Denied 表示开关未启用。全量枚举不截断；
// 前端在条目数大时自行提示「清理后重新扫描可继续发现」。
type RegistryScanDTO struct {
	Denied     bool               `json:"denied"`
	Cancelled  bool               `json:"cancelled,omitempty"` // 用户中断；结果须丢弃
	Entries    []RegistryEntryDTO `json:"entries"`
	Truncated  bool               `json:"truncated"` // 预留：超 200 条时置位提示
	TotalCount int                `json:"totalCount"`
}

// RegistryDeleteDTO 删除结果（备份文件路径供前端展示恢复指引）。
type RegistryDeleteDTO struct {
	OK        bool   `json:"ok"`
	BackupReg string `json:"backupReg,omitempty"`
	Message   string `json:"message,omitempty"`
}

// RegistryService 提供注册表文件关联残留清理（系统维护模块 M6，仅 Windows）。
// 开关 sysmaintRegistry 默认关；扫描只读，删除前 reg.exe export 备份先行，
// 备份失败整批拒绝；备份文件经 backup_ledger 登记。
type RegistryService struct {
	Settings *SettingsService

	cancelMu   sync.Mutex
	scanCancel context.CancelFunc
}

// CancelScan 中断当前注册表扫描（无扫描在跑时返回 false）。
func (s *RegistryService) CancelScan() bool {
	s.cancelMu.Lock()
	defer s.cancelMu.Unlock()
	if s.scanCancel == nil {
		return false
	}
	s.scanCancel()
	return true
}

// Scan 只读扫描 HKCR\Applications 文件关联残留（铁证四条件全过才输出）。
func (s *RegistryService) Scan() RegistryScanDTO {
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
	if s.Settings == nil || !SettingBool(s.Settings, "sysmaintRegistry") {
		return RegistryScanDTO{Denied: true}
	}
	// core 枚举是同步循环：放到 goroutine，select 观察取消，取消即丢弃结果。
	type scanResult struct {
		entries []regresidue.Entry
		err     error
	}
	ch := make(chan scanResult, 1)
	go func() {
		entries, err := regresidue.Scan()
		ch <- scanResult{entries: entries, err: err}
	}()
	var res scanResult
	select {
	case <-ctx.Done():
		return RegistryScanDTO{Cancelled: true}
	case res = <-ch:
	}
	if res.err != nil {
		return RegistryScanDTO{Entries: []RegistryEntryDTO{}}
	}
	entries := res.entries
	out := make([]RegistryEntryDTO, 0, len(entries))
	for _, e := range entries {
		out = append(out, RegistryEntryDTO{
			Path:           e.Path,
			Name:           e.Name,
			AssociatedPath: e.AssociatedPath,
			Issue:          e.Issue,
			RelatedPaths:   e.RelatedPaths,
		})
	}
	return RegistryScanDTO{
		Entries:    out,
		Truncated:  len(out) > 200,
		TotalCount: len(out),
	}
}

// Delete 在备份成功后逐键删除勾选条目。
// **安全语义**：按 Name 从实时扫描结果现查（清单外目标拒绝，对齐 skills 语义）；
// 备份先行（任一键导出失败整批拒绝）；备份文件登记 backup_ledger。
func (s *RegistryService) Delete(names []string) RegistryDeleteDTO {
	if s.Settings == nil || !SettingBool(s.Settings, "sysmaintRegistry") {
		return RegistryDeleteDTO{OK: false, Message: "注册表清理未启用"}
	}
	entries, err := regresidue.Scan()
	if err != nil {
		return RegistryDeleteDTO{OK: false, Message: "扫描失败，已拒绝删除: " + err.Error()}
	}
	// 按用户勾选的 Name 选出实时清单内的条目；清单外的拒绝。
	want := make(map[string]bool, len(names))
	for _, n := range names {
		want[n] = true
	}
	var targets []regresidue.Entry
	for _, e := range entries {
		if want[e.Name] {
			targets = append(targets, e)
		}
	}
	if len(targets) != len(names) {
		return RegistryDeleteDTO{OK: false, Message: "部分条目不在当前扫描结果中，已拒绝删除（请重新扫描后勾选）"}
	}

	res := regresidue.DeleteAll(targets)
	// 备份文件登记 backup_ledger（informational；登记失败不影响已完成的删除；
	// CheckedAt 留空由 saveBackupEntry 自动补 RFC3339）。
	if res.OK && res.BackupReg != "" {
		st := s.Settings.LoadSettings()
		_ = saveBackupEntry(&st, BackupEntry{
			Path:     res.BackupReg,
			Backend:  "regresidue",
			Location: res.BackupReg,
		})
	}
	return RegistryDeleteDTO{OK: res.OK, BackupReg: res.BackupReg, Message: res.Message}
}
