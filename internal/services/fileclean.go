// 本文件是大文件清理与重复文件清理两个服务共享的管线零件：
// DTO、持久化（历史 + 撤销 journal）、候选构造与删除执行循环。
//
// 安全语义与 skills/uninstall 一致：删除只走 clean 管线（safety gate →
// TOCTOU 身份复核 → 回收站），回收站不可用整体拒绝；扫描层不做任何删除。
package services

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/HanoCode/CachePal/internal/core/clean"
	"github.com/HanoCode/CachePal/internal/core/identity"
	"github.com/HanoCode/CachePal/internal/core/scan"
	"github.com/HanoCode/CachePal/internal/core/trash"
)

// FileCleanProgressDTO 是大文件/重复文件扫描的进度与错误载荷。
type FileCleanProgressDTO struct {
	TaskID      string `json:"taskId"`
	Stage       string `json:"stage"` // analyzing | validating | hashing
	CurrentPath string `json:"currentPath,omitempty"`
	// FilesScanned/BytesScanned 是遍历侧计数；FoundItems/FoundBytes 供大文件
	// 使用（已发现候选），HashedFiles 供重复文件使用（已完整读取校验的文件）。
	FilesScanned int64  `json:"filesScanned"`
	BytesScanned int64  `json:"bytesScanned"`
	FoundItems   int64  `json:"foundItems,omitempty"`
	FoundBytes   int64  `json:"foundBytes,omitempty"`
	HashedFiles  int64  `json:"hashedFiles,omitempty"`
	ElapsedMs    int64  `json:"elapsedMs"`
	Error        string `json:"error,omitempty"`
}

// FileCleanItemDTO 是逐项删除结果。
type FileCleanItemDTO struct {
	Path   string `json:"path"`
	Name   string `json:"name,omitempty"`
	Status string `json:"status"` // deleted / skipped / failed
	Note   string `json:"note,omitempty"`
}

// FileCleanResultDTO 是一次批量删除的结果。
type FileCleanResultDTO struct {
	TaskID       string             `json:"taskId"`
	DeletedCount int                `json:"deletedCount"`
	SkippedCount int                `json:"skippedCount"`
	FailedCount  int                `json:"failedCount"`
	Reclaimed    int64              `json:"reclaimed"`
	Undoable     bool               `json:"undoable"`
	Items        []FileCleanItemDTO `json:"items"`
}

// LargeFileEntryDTO 是一条大文件。
type LargeFileEntryDTO struct {
	Name       string `json:"name"`
	Path       string `json:"path"`
	ParentPath string `json:"parentPath"`
	Size       int64  `json:"size"`
	Modified   string `json:"modified"`
}

// LargeFilesResultDTO 是一次大文件扫描（或重过滤）的结果。
type LargeFilesResultDTO struct {
	TaskID        string              `json:"taskId"`
	Roots         []string            `json:"roots"`
	ScannedAt     string              `json:"scannedAt"`
	MinBytes      int64               `json:"minBytes"`
	TotalBytes    int64               `json:"totalBytes"`
	TotalCount    int                 `json:"totalCount"`
	ReturnedCount int                 `json:"returnedCount"`
	Truncated     bool                `json:"truncated"`
	SkippedCount  int                 `json:"skippedCount"`
	Entries       []LargeFileEntryDTO `json:"entries"`
}

// DupEntryDTO 是重复组里的一个副本。
type DupEntryDTO struct {
	Path       string `json:"path"`
	Name       string `json:"name"`
	ParentPath string `json:"parentPath"`
	Size       int64  `json:"size"`
	Modified   string `json:"modified"`
	Policy     string `json:"policy"` // cleanable | protected
}

// DupGroupDTO 是内容相同的一组文件。
type DupGroupDTO struct {
	ID           string        `json:"id"`
	SHA256       string        `json:"sha256"`
	BytesPerFile int64         `json:"bytesPerFile"`
	ReclaimBytes int64         `json:"reclaimBytes"`
	SharedHint   string        `json:"sharedHint"`
	Note         string        `json:"note,omitempty"`
	Members      []DupEntryDTO `json:"members"`
}

// DuplicatesResultDTO 是一次重复扫描的结果（Scan 返回首页，余量走 GetGroups）。
type DuplicatesResultDTO struct {
	TaskID       string        `json:"taskId"`
	Locations    []string      `json:"locations"`
	MinBytes     int64         `json:"minBytes"`
	ScannedAt    string        `json:"scannedAt"`
	FilesScanned int64         `json:"filesScanned"`
	SkippedCount int           `json:"skippedCount"`
	Degraded     bool          `json:"degraded"`
	TotalReclaim int64         `json:"totalReclaim"`
	GroupCount   int           `json:"groupCount"`
	Groups       []DupGroupDTO `json:"groups"` // 首页
}

// DupGroupsPageDTO 是 GetGroups 的一页。
type DupGroupsPageDTO struct {
	TaskID string        `json:"taskId"`
	Offset int           `json:"offset"`
	Total  int           `json:"total"`
	Groups []DupGroupDTO `json:"groups"`
}

// fileCleanJournalDir 是大文件/重复文件清理的持久化目录（历史 + 撤销记录）。
var fileCleanJournalDir = func() string {
	home := homeDir()
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".cachepal", "fileclean-journals")
}()

func fileCleanHistoryPath(source string) string {
	if fileCleanJournalDir == "" || source == "" {
		return ""
	}
	return filepath.Join(fileCleanJournalDir, source+"-history.json")
}

func fileCleanUndoPath(source, taskID string) string {
	if fileCleanJournalDir == "" || source == "" || taskID == "" {
		return ""
	}
	return filepath.Join(fileCleanJournalDir, source, taskID+".json")
}

// saveFileCleanHistory 原子写历史（写临时文件后 rename，避免半截 JSON）。
func saveFileCleanHistory(source string, history []HistoryDTO) error {
	path := fileCleanHistoryPath(source)
	if path == "" {
		return nil
	}
	raw, err := json.MarshalIndent(history, "", "  ")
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

func loadFileCleanHistory(source string) []HistoryDTO {
	path := fileCleanHistoryPath(source)
	if path == "" {
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var history []HistoryDTO
	if json.Unmarshal(raw, &history) != nil {
		return nil
	}
	return history
}

type fileCleanUndoRecord struct {
	TaskID string         `json:"taskId"`
	Items  []clean.Result `json:"items"`
}

func saveFileCleanUndo(source, taskID string, results []clean.Result) error {
	path := fileCleanUndoPath(source, taskID)
	if path == "" {
		return nil
	}
	raw, err := json.MarshalIndent(fileCleanUndoRecord{TaskID: taskID, Items: results}, "", "  ")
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

func loadFileCleanUndo(source, taskID string) ([]clean.Result, error) {
	path := fileCleanUndoPath(source, taskID)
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
	var record fileCleanUndoRecord
	if err := json.Unmarshal(raw, &record); err != nil || record.TaskID != taskID {
		return nil, nil
	}
	return record.Items, nil
}

func discardFileCleanUndo(source, taskID string) {
	if path := fileCleanUndoPath(source, taskID); path != "" {
		_ = os.Remove(path)
	}
}

// largeFileCandidate 把一条大文件包装成 clean 管线候选（risk confirm：
// 用户文件删除是显式勾选的破坏性操作，绝不预选）。
func largeFileCandidate(path string, size int64, snapshots ...identity.FileIdentity) scan.Candidate {
	name := filepath.Base(path)
	snap := identity.Capture(path)
	if len(snapshots) > 0 {
		snap = snapshots[0]
	}
	return scan.Candidate{
		RuleID:      "large-file:" + name,
		Name:        name,
		Risk:        "confirm",
		Kind:        "large-file",
		Category:    "other",
		Paths:       []string{path},
		SizeBytes:   size,
		ItemCount:   1,
		Regenerable: false,
		Impact:      "用户大文件。删除后需自行恢复或重新获取；可从回收站还原",
		Identity:    []identity.FileIdentity{snap},
	}
}

// dupCopyCandidate 把一条重复副本包装成 clean 管线候选。
func dupCopyCandidate(path string, size int64, snapshots ...identity.FileIdentity) scan.Candidate {
	name := filepath.Base(path)
	snap := identity.Capture(path)
	if len(snapshots) > 0 {
		snap = snapshots[0]
	}
	return scan.Candidate{
		RuleID:      "dup-copy:" + name,
		Name:        name,
		Risk:        "confirm",
		Kind:        "duplicate-copy",
		Category:    "other",
		Paths:       []string{path},
		SizeBytes:   size,
		ItemCount:   1,
		Regenerable: false,
		Impact:      "重复副本。同内容文件仍保留至少一份；可从回收站还原",
		Identity:    []identity.FileIdentity{snap},
	}
}

// fileCleanDelete 是两个服务共用的删除循环：回收站可用性整体闸门 →
// 逐候选走 clean 管线（MethodTrash）→ 汇总逐项结果。
func fileCleanDelete(ctx context.Context, executor clean.Executor, cands []scan.Candidate) (FileCleanResultDTO, []clean.Result) {
	result := FileCleanResultDTO{TaskID: newTaskID(), Items: []FileCleanItemDTO{}}
	if t := trash.New(); !t.Available() {
		result.Items = append(result.Items, FileCleanItemDTO{Status: "failed", Note: "回收站不可用，已拒绝执行"})
		result.FailedCount += len(cands)
		return result, nil
	}
	var all []clean.Result
	var freed int64
	for _, c := range cands {
		results := executor.Execute(ctx, []scan.Candidate{c}, false, clean.MethodTrash)
		r := results[0]
		all = append(all, r)
		path := ""
		if len(c.Paths) > 0 {
			path = c.Paths[0]
		}
		if r.Err != nil {
			result.FailedCount++
			result.Items = append(result.Items, FileCleanItemDTO{Path: path, Name: c.Name, Status: "failed", Note: r.Err.Error()})
			continue
		}
		for _, sk := range r.Skipped {
			result.SkippedCount++
			result.Items = append(result.Items, FileCleanItemDTO{Path: sk.Path, Name: c.Name, Status: "skipped", Note: sk.Reason})
		}
		if len(r.Moved) > 0 {
			result.DeletedCount += len(r.Moved)
			freed += r.FreedBytes
			result.Items = append(result.Items, FileCleanItemDTO{Path: path, Name: c.Name, Status: "deleted"})
		}
	}
	result.Reclaimed = freed
	result.Undoable = result.DeletedCount > 0
	return result, all
}

// fileCleanRecord 追加并持久化一条清理历史。
func fileCleanRecord(history *[]HistoryDTO, source string, r FileCleanResultDTO) {
	*history = append([]HistoryDTO{{
		ID:             r.TaskID,
		StartedAt:      time.Now().Format("2006-01-02 15:04:05"),
		ReclaimedBytes: r.Reclaimed,
		DeletedCount:   r.DeletedCount,
		SkippedCount:   r.SkippedCount,
		FailedCount:    r.FailedCount,
		Method:         "trash",
		Undoable:       r.Undoable,
		Source:         source,
		Results:        fileCleanHistoryItems(r.Items),
	}}, *history...)
	_ = saveFileCleanHistory(source, *history)
}

// fileCleanHistoryItems 把逐项结果压成历史页可见的 CleanItemDTO
// （与 uninstallHistoryItems 同款：RuleID 槽位放展示名）。
func fileCleanHistoryItems(items []FileCleanItemDTO) []CleanItemDTO {
	out := make([]CleanItemDTO, 0, len(items))
	for _, it := range items {
		out = append(out, CleanItemDTO{RuleID: it.Name, Status: it.Status, Note: it.Note})
	}
	return out
}
