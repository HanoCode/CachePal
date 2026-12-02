package services

import (
	"strings"
	"time"
)

// CleanWorkbenchEntryDTO 是统一工作台的一条候选项。Key 形如 "cache:<ruleID>" /
// "installer:<path>"；后端按前缀分派到既有服务，前端不能传任意路径。
type CleanWorkbenchEntryDTO struct {
	Key        string `json:"key"`
	Group      string `json:"group"` // cache | installer | residue | startup
	Name       string `json:"name"`
	Detail     string `json:"detail"`
	SizeBytes  int64  `json:"sizeBytes"`
	Selectable bool   `json:"selectable"`
	Default    bool   `json:"default"`
	Target     string `json:"target"`
}

// CleanWorkbenchGroupDTO 是一个聚合分组。
type CleanWorkbenchGroupDTO struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Total  int64  `json:"total"`
	Count  int    `json:"count"`
	Target string `json:"target,omitempty"` // 专门入口的 view name；空表示本页内可勾选清理
}

// CleanWorkbenchDTO 是一次聚合扫描结果。
type CleanWorkbenchDTO struct {
	Groups    []CleanWorkbenchGroupDTO `json:"groups"`
	Entries   []CleanWorkbenchEntryDTO `json:"entries"`
	ScannedAt string                   `json:"scannedAt"`
	Errors    []string                 `json:"errors,omitempty"`
}

// CleanWorkbenchCleanDTO 是统一清理的逐来源结果。
type CleanWorkbenchCleanDTO struct {
	TaskID       string                  `json:"taskId"`
	DeletedCount int                     `json:"deletedCount"`
	Reclaimed    int64                   `json:"reclaimed"`
	UndoTasks    []string                `json:"undoTasks"`
	Items        []CleanWorkbenchItemDTO `json:"items"`
}

type CleanWorkbenchItemDTO struct {
	Key    string `json:"key"`
	Name   string `json:"name"`
	Status string `json:"status"`
	Note   string `json:"note,omitempty"`
}

// CleanWorkbenchService 把既有服务聚合成一次扫描、一个清单、一次确认。
// 不新增领域逻辑：删除仍由各服务自己的 clean 管线执行。
type CleanWorkbenchService struct {
	Task      *TaskService
	Installer *InstallerService
}

// Aggregate 只读聚合可再生缓存与安装包；重扫描类（大文件/重复文件）
// 与应用卸载保留专门入口，不在此隐式触发。
func (s *CleanWorkbenchService) Aggregate() CleanWorkbenchDTO {
	out := CleanWorkbenchDTO{Groups: []CleanWorkbenchGroupDTO{}, Entries: []CleanWorkbenchEntryDTO{}, ScannedAt: time.Now().Format("2006-01-02 15:04:05")}
	if s.Task != nil {
		summary, _ := s.Task.Scan()
		var total int64
		var count int
		for _, src := range summary.Sources {
			for _, it := range src.Items {
				if !it.Selectable || it.SizeBytes <= 0 {
					continue
				}
				out.Entries = append(out.Entries, CleanWorkbenchEntryDTO{
					Key: "cache:" + it.ID, Group: "cache", Name: it.Name,
					Detail: src.Name, SizeBytes: it.SizeBytes, Selectable: true,
					Default: it.DefaultChecked, Target: "dashboard",
				})
				total += it.SizeBytes
				count++
			}
		}
		out.Groups = append(out.Groups, CleanWorkbenchGroupDTO{ID: "cache", Name: "可再生缓存", Total: total, Count: count})
	}
	if s.Installer != nil {
		res := s.Installer.Scan(nil)
		for _, it := range res.Items {
			out.Entries = append(out.Entries, CleanWorkbenchEntryDTO{
				Key: "installer:" + it.Path, Group: "installer", Name: it.Name,
				Detail: it.Source + " · " + strings.ToUpper(it.Kind), SizeBytes: it.Size,
				Selectable: true, Target: "installer",
			})
		}
		out.Groups = append(out.Groups, CleanWorkbenchGroupDTO{ID: "installer", Name: "安装包", Total: res.TotalBytes, Count: len(res.Items)})
	}
	// 重扫描类（大文件/重复文件）、需先选应用的卸载残留、以及非删除动作的启动项
	// 不在本页隐式触发扫描；列出分组并给出直达入口，保持一次聚合的响应速度与安全边界。
	for _, g := range []struct{ id, name, target string }{
		{"largefiles", "大文件", "largefiles"},
		{"dupes", "重复文件", "dupes"},
		{"residue", "卸载残留", "uninstall"},
		{"startup", "开机启动项", "startup"},
	} {
		out.Groups = append(out.Groups, CleanWorkbenchGroupDTO{ID: g.id, Name: g.name, Target: g.target})
	}
	return out
}

// Clean 按 key 前缀分派到既有服务；前端只能提交 Aggregate 返回的 key。
func (s *CleanWorkbenchService) Clean(keys []string, confirmMeasureOnly bool) CleanWorkbenchCleanDTO {
	out := CleanWorkbenchCleanDTO{TaskID: newTaskID(), Items: []CleanWorkbenchItemDTO{}, UndoTasks: []string{}}
	var cacheIDs, installerPaths []string
	for _, key := range keys {
		switch {
		case strings.HasPrefix(key, "cache:"):
			cacheIDs = append(cacheIDs, strings.TrimPrefix(key, "cache:"))
		case strings.HasPrefix(key, "installer:"):
			installerPaths = append(installerPaths, strings.TrimPrefix(key, "installer:"))
		}
	}
	if len(cacheIDs) > 0 && s.Task != nil {
		r := s.Task.Clean(cacheIDs, confirmMeasureOnly)
		out.DeletedCount += r.DeletedCount
		out.Reclaimed += r.Reclaimed
		if r.Undoable {
			out.UndoTasks = append(out.UndoTasks, r.TaskID)
		}
		for _, it := range r.Results {
			out.Items = append(out.Items, CleanWorkbenchItemDTO{Key: "cache:" + it.RuleID, Name: it.RuleID, Status: it.Status, Note: it.Note})
		}
	}
	if len(installerPaths) > 0 && s.Installer != nil {
		res := s.Installer.Scan(nil)
		valid := map[string]bool{}
		for _, it := range res.Items {
			valid[it.Path] = true
		}
		allowed := make([]string, 0, len(installerPaths))
		for _, p := range installerPaths {
			if valid[p] {
				allowed = append(allowed, p)
			}
		}
		if len(allowed) > 0 {
			r := s.Installer.Delete(res.TaskID, allowed)
			out.DeletedCount += r.DeletedCount
			out.Reclaimed += r.Reclaimed
			if r.Undoable {
				out.UndoTasks = append(out.UndoTasks, r.TaskID)
			}
			for _, it := range r.Items {
				out.Items = append(out.Items, CleanWorkbenchItemDTO{Key: "installer:" + it.Path, Name: it.Name, Status: it.Status, Note: it.Note})
			}
		}
	}
	return out
}

// Undo 逐来源撤销一次统一清理（各服务自己的回收站 journal）。
func (s *CleanWorkbenchService) Undo(taskIDs []string) bool {
	all := true
	for _, id := range taskIDs {
		ok := false
		if s.Task != nil {
			ok = s.Task.Undo(id)
		}
		if !ok && s.Installer != nil {
			ok = s.Installer.Undo(id)
		}
		if !ok {
			all = false
		}
	}
	return all
}
