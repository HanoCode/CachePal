package services

import (
	"context"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/HanoCode/CachePal/internal/core/aiagent"
	"github.com/HanoCode/CachePal/internal/core/clean"
	"github.com/HanoCode/CachePal/internal/core/identity"
	"github.com/HanoCode/CachePal/internal/core/rule"
	"github.com/HanoCode/CachePal/internal/core/scan"
	"github.com/HanoCode/CachePal/internal/core/trash"
)

// AIAgentsService 「AI 工具」页的扫描与清理。
//
// 与 SkillsService 同一条删除底座（policy → clean → trash → undo）：
//   - 候选项在进入 clean 管线前逐项通过 safety.Check（保护路径 deny-list、
//     symlink 越狱拦截）；
//   - identity 复检（TOCTOU 防御）由 clean.Executor 自带；
//   - 全部经系统回收站，Undo 从回收站还原；回收站不可用时整体拒绝执行。
//   - 每个条目的风险级别来自注册表（rule.Risk 语义），候选按原级别入管线，
//     不整批降级为 confirm——敏感项（会话记录）必须保持 sensitive 语义。
type AIAgentsService struct {
	ctx context.Context

	mu       sync.Mutex
	executor clean.Executor
	// lastScans 缓存最近一次扫描（按 agentKey），Trash 按勾选路径回查。
	lastScans map[string]aiagent.AgentScan
	// byPath 勾选路径 → 条目（跨 agent 汇总的回查索引）。
	byPath map[string]aiagent.Item
	// identities 保存最近一次扫描时每个条目的路径身份快照。
	identities map[string][]identity.FileIdentity
	// taskRuns 记录每次清理的 clean.Result，供 Undo 精确还原一次运行。
	taskRuns map[string][]clean.Result
}

var _ interface {
	ServiceStartup(context.Context, application.ServiceOptions) error
} = (*AIAgentsService)(nil)

// ServiceStartup 装配删除底座。回收站不可用时 List 正常返回、Trash 整体拒绝。
func (s *AIAgentsService) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	s.ctx = ctx
	bin := trash.New()
	s.executor = clean.NewLocal(newSkillsPolicy(), bin)
	s.lastScans = map[string]aiagent.AgentScan{}
	s.byPath = map[string]aiagent.Item{}
	s.identities = map[string][]identity.FileIdentity{}
	s.taskRuns = map[string][]clean.Result{}
	return nil
}

// List 扫描注册表中的全部 agent，返回清单与条目。
func (s *AIAgentsService) List() AIAgentsListDTO {
	scans := aiagent.ScanAll(homeDir(), aiagent.Registry())

	s.mu.Lock()
	s.lastScans = map[string]aiagent.AgentScan{}
	s.byPath = map[string]aiagent.Item{}
	s.identities = map[string][]identity.FileIdentity{}
	for _, sc := range scans {
		s.lastScans[sc.Key] = sc
		for _, it := range sc.Items {
			ids := make([]identity.FileIdentity, 0, len(it.Paths))
			for _, p := range it.Paths {
				s.byPath[p] = it
				ids = append(ids, identity.Capture(p))
			}
			s.identities[it.AgentKey+"/"+it.TargetID] = ids
		}
	}
	s.mu.Unlock()
	return toAIAgentsListDTO(scans)
}

// AgentItemDTO 是一个可清理条目（对应 aiagent.Item）。
type AgentItemDTO struct {
	AgentKey  string   `json:"agentKey"`
	TargetID  string   `json:"targetID"`
	Name      string   `json:"name"`
	Desc      string   `json:"desc"`
	Risk      string   `json:"risk"`
	Path      string   `json:"path"`
	Paths     []string `json:"paths"`
	SizeBytes int64    `json:"sizeBytes"`
	FileCount int      `json:"fileCount"`
}

// AgentScanDTO 是一个 agent 的扫描结果。
type AgentScanDTO struct {
	Key        string         `json:"key"`
	Name       string         `json:"name"`
	Desc       string         `json:"desc"`
	Icon       string         `json:"icon"`
	Logo       string         `json:"logo,omitempty"`
	Installed  bool           `json:"installed"`
	HomePath   string         `json:"homePath"`
	Items      []AgentItemDTO `json:"items"`
	TotalBytes int64          `json:"totalBytes"`
	ScannedAt  string         `json:"scannedAt"`
}

// AIAgentsListDTO 是全部 agent 的清单。
type AIAgentsListDTO struct {
	Agents     []AgentScanDTO `json:"agents"`
	ScannedAt  string         `json:"scannedAt"`
	TotalBytes int64          `json:"totalBytes"`
}

// toAIAgentsListDTO 把 core 扫描结果转成 DTO。切片必须非 nil，避免前端拿到 null。
func toAIAgentsListDTO(scans []aiagent.AgentScan) AIAgentsListDTO {
	out := AIAgentsListDTO{Agents: make([]AgentScanDTO, 0, len(scans))}
	var total int64
	for _, sc := range scans {
		total += sc.TotalBytes
		dto := AgentScanDTO{
			Key:        sc.Key,
			Name:       sc.Name,
			Desc:       sc.Desc,
			Icon:       sc.Icon,
			Logo:       sc.Logo,
			Installed:  sc.Installed,
			HomePath:   sc.HomePath,
			TotalBytes: sc.TotalBytes,
			ScannedAt:  sc.ScannedAt.Format(time.RFC3339),
			Items:      make([]AgentItemDTO, 0, len(sc.Items)),
		}
		for _, it := range sc.Items {
			paths := it.Paths
			if paths == nil {
				paths = []string{}
			}
			dto.Items = append(dto.Items, AgentItemDTO{
				AgentKey:  it.AgentKey,
				TargetID:  it.TargetID,
				Name:      it.Name,
				Desc:      it.Desc,
				Risk:      it.Risk,
				Path:      it.Path,
				Paths:     paths,
				SizeBytes: it.SizeBytes,
				FileCount: it.FileCount,
			})
		}
		out.Agents = append(out.Agents, dto)
	}
	out.TotalBytes = total
	out.ScannedAt = time.Now().Format(time.RFC3339)
	return out
}

// AgentTrashResultDTO 是一次清理运行的结果。
type AgentTrashResultDTO struct {
	TaskID       string              `json:"taskID"`
	DeletedCount int                 `json:"deletedCount"`
	SkippedCount int                 `json:"skippedCount"`
	FailedCount  int                 `json:"failedCount"`
	Reclaimed    int64               `json:"reclaimed"`
	Undoable     bool                `json:"undoable"`
	Items        []AgentTrashItemDTO `json:"items"`
}

// AgentTrashItemDTO 是逐项清理结果。
type AgentTrashItemDTO struct {
	Path   string `json:"path"`
	Name   string `json:"name"`
	Status string `json:"status"`
	Note   string `json:"note,omitempty"`
}

// agentRiskOf 把条目风险字符串解析回 rule.Risk；未知值按 confirm 处理
// （可勾选、需确认、不预选），绝不静默放宽。
func agentRiskOf(r string) rule.Risk {
	switch rule.Risk(r) {
	case rule.RiskProtected, rule.RiskSensitive, rule.RiskRegret,
		rule.RiskConfirm, rule.RiskSafe, rule.RiskUnknown, rule.RiskMeasureOnly:
		return rule.Risk(r)
	}
	return rule.RiskConfirm
}

// agentImpact 按风险级别给出一句话后果说明（确认页与清单展示用）。
func agentImpact(r rule.Risk) string {
	switch r {
	case rule.RiskSafe:
		return "纯缓存，删除后按需自动重新生成"
	case rule.RiskRegret:
		return "可再生成的内容，删除后无法立即恢复"
	case rule.RiskSensitive:
		return "敏感数据（会话/屏幕记录），删除后无法恢复"
	case rule.RiskConfirm:
		return "日志或下载内容，删除后需重新获取"
	default:
		return "移入系统回收站，可还原"
	}
}

// Trash 把勾选的条目移入系统回收站。只接受最近一次扫描里的已知路径；
// 回收站不可用时整体拒绝，绝不硬删。
func (s *AIAgentsService) Trash(paths []string) AgentTrashResultDTO {
	result := AgentTrashResultDTO{TaskID: newTaskID(), Items: []AgentTrashItemDTO{}}

	s.mu.Lock()
	byPath := s.byPath
	identities := s.identities
	s.mu.Unlock()
	if len(byPath) == 0 {
		result.Items = append(result.Items, AgentTrashItemDTO{Status: "failed", Note: "请先扫描 AI 工具"})
		result.FailedCount++
		return result
	}

	// 勾选路径 → 条目；同一条目的多个路径（glob）归并到一次删除。
	seen := map[string]bool{}
	var cands []scan.Candidate
	for _, p := range paths {
		it, ok := byPath[p]
		if !ok {
			result.Items = append(result.Items, AgentTrashItemDTO{Path: p, Status: "skipped", Note: "不是已识别的 AI 工具条目"})
			result.SkippedCount++
			continue
		}
		if seen[it.AgentKey+"/"+it.TargetID] {
			continue
		}
		seen[it.AgentKey+"/"+it.TargetID] = true
		ids := identities[it.AgentKey+"/"+it.TargetID]
		if len(ids) != len(it.Paths) {
			result.SkippedCount++
			result.Items = append(result.Items, AgentTrashItemDTO{Path: p, Name: it.Name, Status: "skipped", Note: "条目缺少扫描身份快照，请重新扫描"})
			continue
		}
		cands = append(cands, agentCandidate(it, ids))
	}
	if len(cands) == 0 {
		return result
	}

	// 回收站可用性整体闸门：不可用即拒绝执行（与主清理一致）。
	if t := trash.New(); !t.Available() {
		result.Items = append(result.Items, AgentTrashItemDTO{Status: "failed", Note: "回收站不可用，已拒绝执行"})
		result.FailedCount += len(cands)
		return result
	}

	var allResults []clean.Result
	var freed int64
	for _, c := range cands {
		results := s.executor.Execute(s.ctx, []scan.Candidate{c}, false, clean.MethodTrash)
		r := results[0]
		allResults = append(allResults, r)
		if r.Err != nil {
			result.FailedCount++
			result.Items = append(result.Items, AgentTrashItemDTO{Path: c.Paths[0], Name: c.Name, Status: "failed", Note: r.Err.Error()})
			continue
		}
		for _, sk := range r.Skipped {
			result.SkippedCount++
			result.Items = append(result.Items, AgentTrashItemDTO{Path: sk.Path, Name: c.Name, Status: "skipped", Note: sk.Reason})
		}
		if len(r.Moved) > 0 {
			result.DeletedCount += len(r.Moved)
			freed += r.FreedBytes
			result.Items = append(result.Items, AgentTrashItemDTO{Path: c.Paths[0], Name: c.Name, Status: "deleted"})
		}
	}
	result.Reclaimed = freed
	result.Undoable = result.DeletedCount > 0

	s.mu.Lock()
	s.taskRuns[result.TaskID] = allResults
	s.mu.Unlock()
	return result
}

// agentCandidate 把一个条目包装成 clean 管线的候选。
// Risk 保持条目自身级别；勾选与否由前端按同一语义决定（safe 预选、
// protected/unknown 锁定），后端在管线内仍会执行 safety 复检。
func agentCandidate(it aiagent.Item, snapshots ...[]identity.FileIdentity) scan.Candidate {
	ids := make([]identity.FileIdentity, 0, len(it.Paths))
	for _, p := range it.Paths {
		ids = append(ids, identity.Capture(p))
	}
	if len(snapshots) > 0 {
		ids = snapshots[0]
	}
	risk := agentRiskOf(it.Risk)
	return scan.Candidate{
		RuleID:      "aiagent:" + it.AgentKey + ":" + it.TargetID,
		Name:        it.Name,
		Risk:        risk,
		Kind:        "cache",
		Category:    "agent",
		Paths:       it.Paths,
		SizeBytes:   it.SizeBytes,
		ItemCount:   it.FileCount,
		Regenerable: risk == rule.RiskSafe,
		Impact:      agentImpact(risk),
		Identity:    ids,
	}
}

// Undo 按任务 ID 从回收站还原一次清理。
func (s *AIAgentsService) Undo(taskID string) bool {
	s.mu.Lock()
	results, ok := s.taskRuns[taskID]
	s.mu.Unlock()
	if !ok {
		return false
	}
	rep := s.executor.Undo(results)
	return rep != nil && len(rep.Failed) == 0
}
