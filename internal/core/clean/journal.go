package clean

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/HanoCode/CachePal/internal/core/scan"
	"github.com/HanoCode/CachePal/internal/core/trash"
)

// 崩溃恢复台账。清理开始前记录本次要处理的候选项，每完成一项追加其
// 实际移入回收站的条目。进程在清理中途崩溃时，重启后可据此撤销已移动
// 的项，把最坏情况从「回收站里多了一批来源不明的文件」收敛为「可一键撤销」。
//
// 设计约束（design-baseline §5.1 删除路径唯一原则）：
//   - 台账只记录事实，不提供任何新的删除通道；恢复复用 Executor.Undo。
//   - 写入失败不阻断清理（trash-first 本身已保证可恢复），由调用方发事件告知。
//   - 损坏或缺失的台账一律按「无待恢复任务」处理，绝不因此拒绝启动。
//
// 路径由调用方（services 层）注入，core 层不读取 HOME/配置目录。

const journalVersion = 1

// JournalStatus 是台账生命周期状态。
type JournalStatus string

const (
	// JournalRunning 表示清理中途启动、尚未全部完成。
	JournalRunning JournalStatus = "running"
	// JournalCompleted 表示清理正常结束（保留供审计，恢复入口不展示）。
	JournalCompleted JournalStatus = "completed"
)

// JournalEntry 记录一条候选项的执行意图与结果。
type JournalEntry struct {
	RuleID string   `json:"ruleId"`
	Name   string   `json:"name"`
	Paths  []string `json:"paths"`
	// Moved 是该项实际移入回收站的条目；为空表示尚未移动或移动失败。
	Moved []trash.Entry `json:"moved,omitempty"`
	// Done 表示该项已走完执行流程（含全部跳过/失败的分支）。
	Done bool `json:"done"`
}

// Journal 是一次清理的可恢复记录。
type Journal struct {
	Version   int            `json:"version"`
	TaskID    string         `json:"taskId"`
	StartedAt string         `json:"startedAt"`
	Status    JournalStatus  `json:"status"`
	Method    string         `json:"method"`
	Entries   []JournalEntry `json:"entries"`
}

// NewJournal 根据候选项构造运行中的台账。候选信息只保留恢复所需的最小集合：
// 规则 ID、展示名、路径；不落盘 identity/风险等派生数据，避免台账成为第二份事实源。
func NewJournal(taskID string, startedAt time.Time, cands []scan.Candidate, method Method) *Journal {
	j := &Journal{
		Version:   journalVersion,
		TaskID:    taskID,
		StartedAt: startedAt.UTC().Format(time.RFC3339),
		Status:    JournalRunning,
		Method:    string(method),
		Entries:   make([]JournalEntry, 0, len(cands)),
	}
	for _, c := range cands {
		j.Entries = append(j.Entries, JournalEntry{
			RuleID: c.RuleID,
			Name:   c.Name,
			Paths:  append([]string(nil), c.Paths...),
		})
	}
	return j
}

// RecordResultAt 按候选在本次清理中的稳定索引记录结果，避免同一 RuleID 的
// 多个子项被合并到同一条台账项。
func (j *Journal) RecordResultAt(index int, ruleID, name string, moved []trash.Entry) {
	if j == nil {
		return
	}
	if index >= 0 && index < len(j.Entries) {
		j.Entries[index].Done = true
		j.Entries[index].Moved = append(j.Entries[index].Moved, moved...)
		if name != "" {
			j.Entries[index].Name = name
		}
		if ruleID != "" {
			j.Entries[index].RuleID = ruleID
		}
		return
	}
	j.Entries = append(j.Entries, JournalEntry{
		RuleID: ruleID,
		Name:   name,
		Done:   true,
		Moved:  append([]trash.Entry(nil), moved...),
	})
}

// RecordResult 把一次候选执行的结果累加到对应条目。找不到 ruleID 时新建条目，
// 保证即使执行顺序与候选列表不一致也不丢失已移动事实。
func (j *Journal) RecordResult(ruleID, name string, moved []trash.Entry) {
	if j == nil {
		return
	}
	for i := range j.Entries {
		if j.Entries[i].RuleID == ruleID {
			j.RecordResultAt(i, ruleID, name, moved)
			return
		}
	}
	j.RecordResultAt(-1, ruleID, name, moved)
}

// RecordError 把未进入删除阶段的候选项标记为已处理（无移动条目）。
func (j *Journal) RecordError(ruleID, name string) {
	j.RecordResult(ruleID, name, nil)
}

// MarkCompleted 把台账标记为正常结束。
func (j *Journal) MarkCompleted() {
	if j != nil {
		j.Status = JournalCompleted
	}
}

// MovedEntries 汇总所有已移入回收站的条目，供 Executor.Undo 复用。
func (j *Journal) MovedEntries() []trash.Entry {
	if j == nil {
		return nil
	}
	var out []trash.Entry
	for _, e := range j.Entries {
		out = append(out, e.Moved...)
	}
	return out
}

// UncertainEntries 返回「执行意图已登记但没有移动结果」的项数。
// 这类项在崩溃窗口内可能已部分移入回收站，恢复时不自动处理，只提示用户核对。
func (j *Journal) UncertainEntries() int {
	if j == nil {
		return 0
	}
	n := 0
	for _, e := range j.Entries {
		if !e.Done && len(e.Moved) == 0 {
			n++
		}
	}
	return n
}

// SaveJournal 以「临时文件 + 原子 rename」写入台账，避免写入中途崩溃留下半份 JSON。
func SaveJournal(path string, j *Journal) error {
	if path == "" || j == nil {
		return errors.New("empty journal path or nil journal")
	}
	raw, err := json.MarshalIndent(j, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// journalCheckpoint 是追加日志的一条记录，避免每项重写完整候选清单。
type journalCheckpoint struct {
	Index  int           `json:"index"`
	RuleID string        `json:"ruleId"`
	Name   string        `json:"name"`
	Moved  []trash.Entry `json:"moved,omitempty"`
}

// AppendJournalResult 每个完成项立即追加，保留原有逐项崩溃恢复粒度。
func AppendJournalResult(path string, index int, ruleID, name string, moved []trash.Entry) error {
	raw, err := json.Marshal(journalCheckpoint{index, ruleID, name, moved})
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path+".events", os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(append(raw, '\n'))
	closeErr := f.Close()
	if err != nil {
		return err
	}
	return closeErr
}

// LoadJournal 读取台账。文件不存在、JSON 损坏或版本不兼容时返回 (nil, nil)，
// 即「没有可恢复任务」。损坏文件保持原样，下一次清理会原子覆写它。
func LoadJournal(path string) (*Journal, error) {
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
	var j Journal
	if err := json.Unmarshal(raw, &j); err != nil {
		return nil, nil
	}
	if j.Version != journalVersion || len(j.Entries) == 0 {
		return nil, nil
	}
	// 崩溃只可能截断最后一行；已完成的行仍可恢复，损坏中段则停止重放。
	f, err := os.Open(path + ".events")
	if err != nil {
		if os.IsNotExist(err) {
			return &j, nil
		}
		return nil, err
	}
	defer f.Close()
	r := bufio.NewReader(f)
	for {
		line, readErr := r.ReadBytes('\n')
		if readErr != nil {
			if readErr != io.EOF {
				return nil, readErr
			}
			break
		}
		var checkpoint journalCheckpoint
		if json.Unmarshal(line, &checkpoint) != nil {
			break
		}
		j.RecordResultAt(checkpoint.Index, checkpoint.RuleID, checkpoint.Name, checkpoint.Moved)
	}
	return &j, nil
}

// DiscardJournal 删除台账。文件不存在视为成功。
func DiscardJournal(path string) error {
	if path == "" {
		return nil
	}
	if err := os.Remove(path + ".events"); err != nil && !os.IsNotExist(err) {
		return err
	}
	err := os.Remove(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
