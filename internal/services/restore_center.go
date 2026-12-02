package services

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// RestoreCenterService 把分散的恢复材料聚合成一个只读中心。
// 自动恢复只走 clean.Executor.Undo；注册表类备份只展示 .reg 文件，
// 由用户显式导入，不新增第二条恢复通道。
type RestoreCenterService struct {
	Settings *SettingsService
	Task     *TaskService
}

// RestoreCenterEntryDTO 是统一时间线中的一条恢复材料。
type RestoreCenterEntryDTO struct {
	Kind        string `json:"kind"`
	TaskID      string `json:"taskId,omitempty"`
	StartedAt   string `json:"startedAt,omitempty"`
	Original    string `json:"original,omitempty"`
	TrashedName string `json:"trashedName,omitempty"`
	Location    string `json:"location,omitempty"`
	CheckedAt   string `json:"checkedAt,omitempty"`
	Source      string `json:"source,omitempty"`
	Exists      bool   `json:"exists"`
	Undoable    bool   `json:"undoable"`
}

// RestoreCenterDTO 是统一恢复中心的完整响应。
type RestoreCenterDTO struct {
	Entries        []RestoreCenterEntryDTO `json:"entries"`
	UndoableCount  int                     `json:"undoableCount"`
	BackupDirEmpty bool                    `json:"backupDirEmpty"`
}

// List 聚合可撤销清理台账与登记过的盘外备份。查询失败按空集合处理，
// 不让一个坏文件阻塞整个中心。
func (s *RestoreCenterService) List() RestoreCenterDTO {
	out := RestoreCenterDTO{Entries: []RestoreCenterEntryDTO{}, BackupDirEmpty: true}
	for _, h := range s.Task.GetHistory() {
		for _, snap := range h.Snapshot {
			out.Entries = append(out.Entries, RestoreCenterEntryDTO{
				Kind:        "clean",
				TaskID:      h.ID,
				StartedAt:   h.StartedAt,
				Original:    snap.OriginalPath,
				TrashedName: snap.TrashedName,
				Source:      h.Source,
				Exists:      true,
				Undoable:    h.Undoable,
			})
		}
	}
	st := s.Settings.LoadSettings()
	if ledger := loadLedger(&st); len(ledger.Entries) > 0 {
		for _, e := range ledger.Entries {
			if strings.HasSuffix(e.Location, ".reg") {
				out.BackupDirEmpty = false
			}
			out.Entries = append(out.Entries, RestoreCenterEntryDTO{
				Kind:      "backup",
				Original:  e.Path,
				Location:  e.Location,
				CheckedAt: e.CheckedAt,
				Source:    e.Backend,
				Exists:    fileExists(e.Location),
			})
		}
	}
	sort.Slice(out.Entries, func(i, j int) bool {
		return timestamp(out.Entries[i]) > timestamp(out.Entries[j])
	})
	for _, e := range out.Entries {
		if e.Undoable {
			out.UndoableCount++
		}
	}
	return out
}

// Undo 复用 TaskService.Undo；恢复中心不新增执行通道。
func (s *RestoreCenterService) Undo(taskID string) string {
	if taskID == "" {
		return "task id is required"
	}
	if s.Task.Undo(taskID) {
		return ""
	}
	return "restore failed"
}

// OpenBackupLocation 打开备份文件所在目录；前端在访达中定位文件。
func (s *RestoreCenterService) OpenBackupLocation(location string) string {
	if location == "" || !fileExists(location) {
		return "backup file not found"
	}
	dir := filepath.Dir(location)
	if dir == "" {
		return "backup directory unavailable"
	}
	return (&SettingsService{}).OpenPath(dir)
}

func fileExists(path string) bool {
	if path == "" {
		return false
	}
	_, err := os.Stat(path)
	return err == nil
}

func timestamp(e RestoreCenterEntryDTO) string {
	if e.StartedAt != "" {
		return e.StartedAt
	}
	return e.CheckedAt
}
