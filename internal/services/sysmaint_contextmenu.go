package services

import (
	"context"
	"sync"

	"github.com/HanoCode/CachePal/internal/core/sysmaint/contextmenu"
)

// ContextMenuEntryDTO 直通 core.Entry。
type ContextMenuEntryDTO = contextmenu.Entry

// ContextMenuScanDTO 扫描响应；Denied 表示 sysmaintContextMenu 未启用。
type ContextMenuScanDTO struct {
	Denied         bool                  `json:"denied"`
	Cancelled      bool                  `json:"cancelled,omitempty"`
	Entries        []ContextMenuEntryDTO `json:"entries"`
	InvalidCount   int                   `json:"invalidCount"`
	ScanDurationMS int64                 `json:"scanDurationMs"`
}

// ContextMenuDeleteDTO 删除结果（BackupReg 是 .reg 备份文件路径）。
type ContextMenuDeleteDTO = contextmenu.DeleteResult

// ContextMenuService 提供 Windows 注册表右键菜单残留清理（系统维护模块，仅 Windows）。
// 开关 sysmaintContextMenu 默认关；扫描只读，删除前逐键 reg.exe export 备份，
// 任一键备份失败整批拒绝；删除时现查复判，目标仍存在即拒绝。
type ContextMenuService struct {
	Settings *SettingsService

	cancelMu   sync.Mutex
	scanCancel context.CancelFunc
}

// CancelScan 中断当前扫描（无扫描在跑时返回 false）。
func (s *ContextMenuService) CancelScan() bool {
	s.cancelMu.Lock()
	defer s.cancelMu.Unlock()
	if s.scanCancel == nil {
		return false
	}
	s.scanCancel()
	return true
}

// Scan 只读扫描右键菜单条目并三态分类。
func (s *ContextMenuService) Scan() ContextMenuScanDTO {
	if s.Settings == nil || !SettingBool(s.Settings, "sysmaintContextMenu") {
		return ContextMenuScanDTO{Denied: true, Entries: []ContextMenuEntryDTO{}}
	}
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

	result, err := contextmenu.Scan(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return ContextMenuScanDTO{Cancelled: true, Entries: []ContextMenuEntryDTO{}}
		}
		return ContextMenuScanDTO{Entries: []ContextMenuEntryDTO{}}
	}
	if result.Entries == nil {
		result.Entries = []ContextMenuEntryDTO{}
	}
	return ContextMenuScanDTO{
		Entries:        result.Entries,
		InvalidCount:   result.InvalidCount,
		ScanDurationMS: result.ScanDurationMS,
	}
}

// Delete 删除勾选条目：备份先行 + 现查复判；备份文件登记 backup_ledger。
func (s *ContextMenuService) Delete(reqs []contextmenu.DeleteRequest) ContextMenuDeleteDTO {
	if s.Settings == nil || !SettingBool(s.Settings, "sysmaintContextMenu") {
		return ContextMenuDeleteDTO{Message: "右键菜单清理未启用"}
	}
	res := contextmenu.Delete(reqs)
	if res.BackupReg != "" {
		st := s.Settings.LoadSettings()
		_ = saveBackupEntry(&st, BackupEntry{
			Path:     res.BackupReg,
			Backend:  "contextmenu",
			Location: res.BackupReg,
		})
	}
	return res
}

// OpenBackupDir 打开 .reg 备份目录（误删后双击备份导入恢复）。
func (s *ContextMenuService) OpenBackupDir() string {
	if s.Settings == nil || !SettingBool(s.Settings, "sysmaintContextMenu") {
		return "右键菜单清理未启用"
	}
	dir, err := contextmenu.BackupDir()
	if err != nil {
		return err.Error()
	}
	return s.Settings.OpenPath(dir)
}
