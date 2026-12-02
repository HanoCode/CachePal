package services

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/HanoCode/CachePal/internal/core/clean"
)

// 深度清理的「清理前快照」不是文件系统副本，而是本次执行实际移入回收站的
// 条目台账。它与历史记录分开存放：历史可以清空、快照仍可从回收站还原；
// 回滚只把条目交回 clean.Executor.Undo，不引入第二条删除/恢复通道。

// CleanSnapshotEntryDTO 是历史页展示的一条可还原条目。
type CleanSnapshotEntryDTO struct {
	RuleID       string `json:"ruleId,omitempty"`
	OriginalPath string `json:"originalPath"`
	TrashedName  string `json:"trashedName,omitempty"`
	SizeBytes    int64  `json:"sizeBytes"`
	MovedAt      string `json:"movedAt,omitempty"`
}

type cleanSnapshotRecord struct {
	TaskID    string         `json:"taskId"`
	CreatedAt string         `json:"createdAt"`
	Items     []clean.Result `json:"items"`
}

func cleanSnapshotDir() string {
	home := homeDir()
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".cachepal", "undo", "clean")
}

func cleanSnapshotPath(taskID string) string {
	dir := cleanSnapshotDir()
	if dir == "" || taskID == "" {
		return ""
	}
	return filepath.Join(dir, taskID+".json")
}

// saveCleanSnapshot 原子写入本次清理实际移动过的条目。跳过没有 Moved 的结果，
// 使永久删除和失败项都不会出现在可撤销台账中。
func saveCleanSnapshot(taskID string, results []clean.Result) error {
	path := cleanSnapshotPath(taskID)
	if path == "" {
		return fmt.Errorf("snapshot path unavailable")
	}
	items := make([]clean.Result, 0, len(results))
	for _, r := range results {
		if len(r.Moved) == 0 {
			continue
		}
		items = append(items, clean.Result{
			RuleID: r.RuleID,
			Moved:  r.Moved,
		})
	}
	if len(items) == 0 {
		return nil
	}
	rec := cleanSnapshotRecord{
		TaskID:    taskID,
		CreatedAt: timeNow().UTC().Format("2006-01-02T15:04:05Z"),
		Items:     items,
	}
	raw, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// loadCleanSnapshot 读取一次清理的撤销台账。文件不存在返回 nil, nil；
// 内容损坏或 taskID 不一致返回错误，调用方必须当作「不可撤销」处理。
func loadCleanSnapshot(taskID string) ([]clean.Result, error) {
	path := cleanSnapshotPath(taskID)
	if path == "" {
		return nil, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var rec cleanSnapshotRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		return nil, err
	}
	if rec.TaskID != taskID {
		return nil, fmt.Errorf("snapshot task mismatch")
	}
	return rec.Items, nil
}

// discardCleanSnapshot 在撤销成功后移除台账；回收站已被系统清空时同样移除，
// 避免历史页长期显示一个永远无法完成的撤销入口。
func discardCleanSnapshot(taskID string) {
	if path := cleanSnapshotPath(taskID); path != "" {
		_ = os.Remove(path)
	}
}

// cleanSnapshotEntries 把撤销台账压平为历史页可展示的条目清单。
func cleanSnapshotEntries(results []clean.Result) []CleanSnapshotEntryDTO {
	var out []CleanSnapshotEntryDTO
	for _, r := range results {
		for _, m := range r.Moved {
			out = append(out, CleanSnapshotEntryDTO{
				RuleID:       r.RuleID,
				OriginalPath: m.OriginalPath,
				TrashedName:  m.TrashedName,
				SizeBytes:    m.Size,
				MovedAt:      m.MovedAt,
			})
		}
	}
	return out
}
