package services

import (
	"context"
	"errors"
	"log"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/HanoCode/CachePal/internal/core/clean"
	"github.com/HanoCode/CachePal/internal/core/identity"
	"github.com/HanoCode/CachePal/internal/core/rule"
	"github.com/HanoCode/CachePal/internal/core/safety"
	"github.com/HanoCode/CachePal/internal/core/scan"
	"github.com/HanoCode/CachePal/internal/core/skills"
	"github.com/HanoCode/CachePal/internal/core/trash"
)

// SkillsService 技能清单与移除。定位是「清单 + 问题标记 + 安全移除」：
// 不做安装、升级、分发（那是 skills-manager 的领域）。
//
// 删除复用与缓存清理同一条删除底座（policy → clean → trash → undo）：
//   - 候选项在进入 clean 管线前逐项通过 safety.Check（保护路径 deny-list、
//     symlink 越狱拦截）；
//   - identity 复检（TOCTOU 防御）由 clean.Executor 自带；
//   - 全部经系统回收站，Undo 从回收站还原；回收站不可用时整体拒绝执行。
type SkillsService struct {
	ctx context.Context

	Settings *SettingsService

	mu       sync.Mutex
	executor clean.Executor
	// taskRuns 记录每次移除的 clean.Result，供 Undo 精确还原一次运行。
	taskRuns map[string][]clean.Result
	// lastSummary 缓存最近一次清单，移除按用户勾选的绝对路径执行。
	lastSummary *skills.Summary

	checkCancelMu sync.Mutex
	checkCancel   context.CancelFunc
}

// CancelSkillUpdateCheck 中断当前更新检查（无检查在跑时返回 false）。
// 取消后 checkSkillUpdates 丢弃本次结果，前端保留上次列表。
func (s *SkillsService) CancelSkillUpdateCheck() bool {
	s.checkCancelMu.Lock()
	defer s.checkCancelMu.Unlock()
	if s.checkCancel == nil {
		return false
	}
	s.checkCancel()
	return true
}

var _ interface {
	ServiceStartup(context.Context, application.ServiceOptions) error
} = (*SkillsService)(nil)

// ServiceStartup 装配删除底座。回收站不可用时 List 正常返回、Trash 整体拒绝。
func (s *SkillsService) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	s.ctx = ctx
	bin := trash.New()
	s.executor = clean.NewLocal(newSkillsPolicy(), bin)
	s.taskRuns = map[string][]clean.Result{}
	return nil
}

// newSkillsPolicy 构造技能删除专用的 safety 策略：沿用内置规则的保护列表
// （全局 deny-list：~/.ssh、~/.config 等），保证任何技能目录下的受保护路径
// 不会被误删。软链不跟随（被动拒绝）。
func newSkillsPolicy() *safety.Policy {
	reg, err := rule.LoadBuiltin()
	paths := currentProtectedPaths()
	if err != nil {
		return safety.NewPolicy(homeDir(), nil, paths, nil, false)
	}
	return safety.NewPolicy(homeDir(), reg.Protected, paths, nil, false)
}

// skillDirsOf 读取设置中的技能目录；未配置时用内置默认列表。
func (s *SkillsService) skillDirsOf() []string {
	if st := s.settings(); st != nil && len(st.SkillDirs) > 0 {
		return st.SkillDirs
	}
	return []string{"~/.agents/skills", "~/.claude/skills", "~/.codex/skills", "~/.config/opencode/skills", "~/.workbuddy/skills"}
}

// settings 返回当前设置；未注入时返回 nil（调用方需容忍）。
func (s *SkillsService) settings() *Settings {
	if s.Settings == nil {
		return nil
	}
	st := s.Settings.LoadSettings()
	return &st
}

// skillsEnabled 在功能总开关关闭时拒绝破坏性/网络操作；无设置时保持兼容。
func (s *SkillsService) skillsEnabled() error {
	st := s.settings()
	if st != nil && !st.SkillsManagement {
		return errors.New("技能管理已关闭")
	}
	return nil
}

// List 扫描全部技能目录，返回清单。
// skillsManagement 关闭时返回空清单（功能开关在设置中心）。
func (s *SkillsService) List() SkillsListDTO {
	st := s.settings()
	if st != nil && !st.SkillsManagement {
		return SkillsListDTO{Skills: []SkillInfoDTO{}}
	}

	sc := skills.Scanner{Dirs: s.skillDirsOf(), Home: homeDir()}
	sum, err := sc.Scan()
	if err != nil {
		log.Println("skills scan:", err)
		return SkillsListDTO{Skills: []SkillInfoDTO{}}
	}

	s.mu.Lock()
	s.lastSummary = sum
	s.mu.Unlock()
	return toSkillsListDTO(sum)
}

// SkillInfoDTO 是一个技能条目（对应 skills.Info）。
type SkillInfoDTO struct {
	Dir         string   `json:"dir"`
	Name        string   `json:"name"`
	DirName     string   `json:"dirName"`
	Description string   `json:"description,omitempty"`
	Path        string   `json:"path"`
	Link        bool     `json:"link"`
	LinkTarget  string   `json:"linkTarget,omitempty"`
	LinkValid   bool     `json:"linkValid"`
	SizeBytes   int64    `json:"sizeBytes"`
	FileCount   int      `json:"fileCount"`
	Hash        string   `json:"hash,omitempty"`
	Issues      []string `json:"issues,omitempty"`
	Modified    string   `json:"modified,omitempty"`
	InstalledAt string   `json:"installedAt,omitempty"`
}

// SkillsListDTO 是技能清单。
type SkillsListDTO struct {
	Dirs       []string       `json:"dirs"`
	Skills     []SkillInfoDTO `json:"skills"`
	TotalBytes int64          `json:"totalBytes"`
	ScannedAt  string         `json:"scannedAt"`
}

// toSkillsListDTO 把 core Summary 转成 DTO。切片必须非 nil，避免前端拿到 null。
func toSkillsListDTO(sum *skills.Summary) SkillsListDTO {
	out := SkillsListDTO{
		Dirs:       sum.Dirs,
		TotalBytes: sum.TotalBytes,
		ScannedAt:  sum.ScannedAt.Format(time.RFC3339),
		Skills:     make([]SkillInfoDTO, 0, len(sum.Skills)),
	}
	if out.Dirs == nil {
		out.Dirs = []string{}
	}
	for _, si := range sum.Skills {
		issues := si.Issues
		if issues == nil {
			issues = []string{}
		}
		out.Skills = append(out.Skills, SkillInfoDTO{
			Dir:         si.Dir,
			Name:        si.Name,
			DirName:     si.DirName,
			Description: si.Description,
			Path:        si.Path,
			Link:        si.Link,
			LinkTarget:  si.LinkTarget,
			LinkValid:   si.LinkValid,
			SizeBytes:   si.SizeBytes,
			FileCount:   si.FileCount,
			Hash:        si.Hash,
			Issues:      issues,
			Modified:    si.Modified,
			InstalledAt: si.InstalledAt,
		})
	}
	return out
}

// SkillTrashResultDTO 是一次移除运行的结果。
type SkillTrashResultDTO struct {
	TaskID       string `json:"taskID"`
	DeletedCount int    `json:"deletedCount"`
	SkippedCount int    `json:"skippedCount"`
	FailedCount  int    `json:"failedCount"`
	Reclaimed    int64  `json:"reclaimed"`
	Undoable     bool   `json:"undoable"`
	// Items 逐项结果：key=路径，status=deleted/skipped/failed，note=原因。
	Items []SkillTrashItemDTO `json:"items"`
}

// SkillTrashItemDTO 是逐项移除结果。
type SkillTrashItemDTO struct {
	Path   string `json:"path"`
	Name   string `json:"name"`
	Status string `json:"status"`
	Note   string `json:"note,omitempty"`
}

// Trash 把用户勾选的技能移入系统回收站。
//
// 约束（对齐 cleanzo 技能管理的安全约束）：
//   - 只接受已知技能根目录的直接子项；目录外路径一律拒绝（not-a-skill）。
//   - 软链只移软链本身，不动目标。
//   - 删除经 clean.Executor：safety 闸门 → identity 复检 → 回收站。
//   - 回收站不可用时整体拒绝，绝不硬删。
func (s *SkillsService) Trash(paths []string) SkillTrashResultDTO {
	result := SkillTrashResultDTO{TaskID: newTaskID(), Items: []SkillTrashItemDTO{}}
	if err := s.skillsEnabled(); err != nil {
		result.Items = append(result.Items, SkillTrashItemDTO{Status: "failed", Note: err.Error()})
		result.FailedCount++
		return result
	}

	s.mu.Lock()
	sum := s.lastSummary
	s.mu.Unlock()
	if sum == nil {
		result.Items = append(result.Items, SkillTrashItemDTO{Status: "failed", Note: "请先扫描技能清单"})
		result.FailedCount++
		return result
	}

	// 把勾选路径解析为已知条目；目录外 / 不在清单里的路径一律拒绝。
	valid := map[string]skills.Info{}
	for _, si := range sum.Skills {
		valid[si.Path] = si
	}
	var cands []scan.Candidate
	for _, p := range paths {
		si, ok := valid[p]
		if !ok {
			result.Items = append(result.Items, SkillTrashItemDTO{Path: p, Status: "skipped", Note: "不是已识别的技能条目"})
			result.SkippedCount++
			continue
		}
		cands = append(cands, skillCandidate(si))
	}
	if len(cands) == 0 {
		return result
	}

	// 回收站可用性整体闸门：不可用即拒绝执行（与主清理一致）。
	if t := trash.New(); !t.Available() {
		result.Items = append(result.Items, SkillTrashItemDTO{Status: "failed", Note: "回收站不可用，已拒绝执行"})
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
			result.Items = append(result.Items, SkillTrashItemDTO{Path: c.Paths[0], Name: c.Name, Status: "failed", Note: r.Err.Error()})
			continue
		}
		for _, sk := range r.Skipped {
			result.SkippedCount++
			result.Items = append(result.Items, SkillTrashItemDTO{Path: sk.Path, Name: c.Name, Status: "skipped", Note: sk.Reason})
		}
		if len(r.Moved) > 0 {
			result.DeletedCount += len(r.Moved)
			freed += r.FreedBytes
			result.Items = append(result.Items, SkillTrashItemDTO{Path: c.Paths[0], Name: c.Name, Status: "deleted"})
		}
	}
	result.Reclaimed = freed
	result.Undoable = result.DeletedCount > 0

	// 记录本次运行，供 Undo 精确还原。
	s.mu.Lock()
	s.taskRuns[result.TaskID] = allResults
	s.mu.Unlock()
	return result
}

// skillCandidate 把一个技能条目包装成 clean 管线的候选。
// Risk 定为 confirm（技能本体可再生成本高：需要重新下载/重写，
// 不是纯缓存，不能进 safe 预选；confirm 在主流程里是「提供但不预选」，
// 技能页自身维护勾选状态，不受影响）。Kind 用 KindSkill。
func skillCandidate(si skills.Info) scan.Candidate {
	snap := identity.Capture(si.Path)
	return scan.Candidate{
		RuleID:      "skill:" + si.DirName,
		Name:        si.Name,
		Risk:        "confirm",
		Kind:        "skill",
		Category:    "agent",
		Paths:       []string{si.Path},
		SizeBytes:   si.SizeBytes,
		ItemCount:   si.FileCount,
		Regenerable: true,
		Impact:      "技能本体。移除后相应工具不再加载该技能；可从回收站还原",
		Identity:    []identity.FileIdentity{snap},
	}
}

// Undo 按任务 ID 从回收站还原一次技能移除。
func (s *SkillsService) Undo(taskID string) bool {
	s.mu.Lock()
	results, ok := s.taskRuns[taskID]
	s.mu.Unlock()
	if !ok {
		return false
	}
	rep := s.executor.Undo(results)
	return rep != nil && len(rep.Failed) == 0
}

// expandSkillPath 展开 ~ 前缀（与 core Scanner 一致），供路径校验使用。
func expandSkillPath(p, home string) string {
	if !strings.HasPrefix(p, "~") {
		return p
	}
	if home == "" {
		return ""
	}
	return filepath.Join(home, p[1:])
}
