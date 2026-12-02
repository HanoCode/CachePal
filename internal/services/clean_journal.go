package services

import (
	"os"
	"path/filepath"
	"sort"

	"github.com/HanoCode/CachePal/internal/core/clean"
	"github.com/HanoCode/CachePal/internal/core/scan"
	"github.com/HanoCode/CachePal/internal/core/trash"
)

// 崩溃恢复台账的服务层封装。台账按 taskID 分文件存放，避免手动清理与定时
// 清理并发时互相覆盖；每个文件由 core/clean 的原子写保证半份 JSON 不会出现。
// 恢复只复用 Executor.Undo（删除路径唯一原则），不新开任何删除/恢复通道。

// cleanJournalDir 返回台账目录；home 不可用时返回空串（不持久化）。
func cleanJournalDir() string {
	home := homeDir()
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".cachepal", "journals")
}

// cleanJournalPath 返回单个 task 的台账文件路径。
func cleanJournalPath(taskID string) string {
	dir := cleanJournalDir()
	if dir == "" || taskID == "" {
		return ""
	}
	return filepath.Join(dir, taskID+".json")
}

// startCleanJournal 在清理执行前落盘台账。写入失败只发事件、不阻断清理：
// trash-first 已保证已移动项可从回收站找回，台账只是把它变成一键撤销。
func (t *TaskService) startCleanJournal(taskID string, cands []scan.Candidate, method clean.Method) {
	t.mu.Lock()
	if t.activeCleanTasks == nil {
		t.activeCleanTasks = map[string]bool{}
	}
	t.activeCleanTasks[taskID] = true
	t.mu.Unlock()

	path := cleanJournalPath(taskID)
	if path == "" {
		return
	}
	j := clean.NewJournal(taskID, timeNow(), cands, method)
	if err := clean.SaveJournal(path, j); err != nil {
		t.emit(EventError, "无法写入清理恢复记录："+err.Error())
	}
}

// checkpointCleanJournal 在单个候选项执行后累加其已移动条目。失败只发事件，
// 不回滚已完成的操作（trash-first 下最坏情况仍是回收站里多一批文件）。
func (t *TaskService) checkpointCleanJournal(taskID string, index int, ruleID, name string, moved []trash.Entry) {
	path := cleanJournalPath(taskID)
	if path == "" {
		return
	}
	j, err := clean.LoadJournal(path)
	if err != nil || j == nil {
		return
	}
	j.RecordResultAt(index, ruleID, name, moved)
	if err := clean.SaveJournal(path, j); err != nil {
		t.emit(EventError, "更新清理恢复记录失败："+err.Error())
	}
}

// finishCleanJournal 标记清理正常结束并删除崩溃恢复台账。正常完成后的撤销
// 走历史页：优先 taskRuns 内存台账，重启后回退到 clean_snapshot.go 的持久化快照。
func (t *TaskService) finishCleanJournal(taskID string) {
	t.mu.Lock()
	delete(t.activeCleanTasks, taskID)
	t.mu.Unlock()

	path := cleanJournalPath(taskID)
	if path == "" {
		return
	}
	if err := clean.DiscardJournal(path); err != nil {
		t.emit(EventError, "清除清理恢复记录失败："+err.Error())
	}
}

// isCleanActive 判断 taskID 是否属于本进程正在执行的清理。
func (t *TaskService) isCleanActive(taskID string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.activeCleanTasks[taskID]
}

// PendingCleanDTO 是一次未完成清理的恢复预览，供前端在启动时展示。
type PendingCleanDTO struct {
	TaskID         string `json:"taskId"`
	StartedAt      string `json:"startedAt"`
	MovedCount     int    `json:"movedCount"`
	UncertainCount int    `json:"uncertainCount"`
	TotalCount     int    `json:"totalCount"`
}

// RecoverResultDTO 汇总一次恢复的结果。
type RecoverResultDTO struct {
	Restored       int `json:"restored"`
	Missing        int `json:"missing"`
	Failed         int `json:"failed"`
	UncertainCount int `json:"uncertainCount"`
}

// listPendingJournals 扫描台账目录，返回所有运行中的台账（按开始时间升序），
// 并排除本进程正在执行的任务。目录不存在是常态；损坏文件由 core 层视为空并跳过。
func (t *TaskService) listPendingJournals() []*clean.Journal {
	dir := cleanJournalDir()
	if dir == "" {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var pending []*clean.Journal
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".json" {
			continue
		}
		j, err := clean.LoadJournal(filepath.Join(dir, e.Name()))
		if err != nil || j == nil || j.Status != clean.JournalRunning {
			continue
		}
		if t.isCleanActive(j.TaskID) {
			continue
		}
		pending = append(pending, j)
	}
	sort.Slice(pending, func(i, k int) bool {
		return pending[i].StartedAt < pending[k].StartedAt
	})
	return pending
}

// PendingCleans 返回所有未完成清理的恢复预览。只读，不改变任何文件。
func (t *TaskService) PendingCleans() []PendingCleanDTO {
	pending := t.listPendingJournals()
	out := make([]PendingCleanDTO, 0, len(pending))
	for _, j := range pending {
		out = append(out, PendingCleanDTO{
			TaskID:         j.TaskID,
			StartedAt:      j.StartedAt,
			MovedCount:     len(j.MovedEntries()),
			UncertainCount: j.UncertainEntries(),
			TotalCount:     len(j.Entries),
		})
	}
	return out
}

// RecoverPending 撤销所有未完成清理中已移入回收站的条目，并清除对应台账。
// 只调用 Executor.Undo（与用户手动撤销同一条路径）；永久删除项在 Undo 报告里
// 记为 Missing，不做任何补救性删除。无法确认是否已移动的项只计数提示，不动手。
func (t *TaskService) RecoverPending() RecoverResultDTO {
	pending := t.listPendingJournals()
	rep := RecoverResultDTO{}
	for _, j := range pending {
		rep.UncertainCount += j.UncertainEntries()
		moved := j.MovedEntries()
		if len(moved) > 0 {
			results := []clean.Result{{Moved: moved}}
			r := t.executor.Undo(results)
			rep.Restored += len(r.Restored)
			rep.Missing += len(r.Missing)
			rep.Failed += len(r.Failed)
			if len(r.Failed) > 0 {
				// 失败项保留台账，用户修复权限/路径冲突后可再次恢复。
				continue
			}
		}
		if err := clean.DiscardJournal(cleanJournalPath(j.TaskID)); err != nil {
			t.emit(EventError, "清除恢复记录失败："+err.Error())
		}
	}
	return rep
}
