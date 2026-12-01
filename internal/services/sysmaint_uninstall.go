package services

import (
	"context"
	"path/filepath"
	"strings"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/HanoCode/CachePal/internal/core/clean"
	"github.com/HanoCode/CachePal/internal/core/identity"
	"github.com/HanoCode/CachePal/internal/core/scan"
	"github.com/HanoCode/CachePal/internal/core/sysmaint/uninstall"
	"github.com/HanoCode/CachePal/internal/core/trash"
)

// AppDTO 是一条已安装应用。
type AppDTO struct {
	Name      string        `json:"name"`
	Path      string        `json:"path"`
	BundleID  string        `json:"bundleId"`
	Version   string        `json:"version"`
	SizeBytes int64         `json:"sizeBytes,omitempty"`
	Running   bool          `json:"running"`
	Protected bool          `json:"protected"` // 保护名单内，不可卸载
	Leftovers []LeftoverDTO `json:"leftovers"` // 预发现残留，供 UI 预览
}

// LeftoverDTO 是一条残留。
type LeftoverDTO struct {
	Path     string `json:"path"`
	Location string `json:"location"`
	Kind     string `json:"kind"`
}

// AppListDTO 清单响应；Denied 表示开关未启用。
type AppListDTO struct {
	Denied bool     `json:"denied"`
	Apps   []AppDTO `json:"apps"`
}

// UninstallItemDTO 是逐项结果。
type UninstallItemDTO struct {
	Path   string `json:"path"`
	Name   string `json:"name"`
	Status string `json:"status"` // deleted / skipped / failed
	Note   string `json:"note,omitempty"`
}

// UninstallResultDTO 是一次卸载的结果。
type UninstallResultDTO struct {
	TaskID       string             `json:"taskId"`
	DeletedCount int                `json:"deletedCount"`
	SkippedCount int                `json:"skippedCount"`
	FailedCount  int                `json:"failedCount"`
	Reclaimed    int64              `json:"reclaimed"`
	Undoable     bool               `json:"undoable"`
	Items        []UninstallItemDTO `json:"items"`
}

// UninstallService 提供应用卸载（系统维护模块 M4）。删除复用 skills 同款
// clean 管线（safety.Check → clean → trash → undo），回收站不可用整体拒绝。
type UninstallService struct {
	ctx      context.Context
	Settings *SettingsService

	mu       sync.Mutex
	executor clean.Executor
	taskRuns map[string][]clean.Result
}

var _ interface {
	ServiceStartup(context.Context, application.ServiceOptions) error
} = (*UninstallService)(nil)

// ServiceStartup 装配删除底座（与 SkillsService 同款构造）。
func (s *UninstallService) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	s.ctx = ctx
	bin := trash.New()
	s.executor = clean.NewLocal(newSkillsPolicy(), bin) // 与 skills 共用同一 safety 策略
	s.taskRuns = map[string][]clean.Result{}
	return nil
}

// List 返回已安装应用清单（含预发现残留与保护标记）。
// IgnoreOrphan 将应用的 bundle ID 添加到“始终忽略”列表。
// 被忽略的应用在后续残留扫描中自动跳过。对应 PureMac ignoredOrphansKey 模式。
func (s *UninstallService) IgnoreOrphan(bundleID string) bool {
	if s.Settings == nil || !SettingBool(s.Settings, "sysmaintUninstall") {
		return false
	}
	return uninstall.MarkIgnoredOrphan(bundleID)
}

func (s *UninstallService) List() AppListDTO {
	if s.Settings == nil || !SettingBool(s.Settings, "sysmaintUninstall") {
		return AppListDTO{Denied: true}
	}
	apps, err := uninstall.InstalledApps()
	if err != nil {
		return AppListDTO{Apps: []AppDTO{}}
	}
	out := make([]AppDTO, 0, len(apps))
	for _, a := range apps {
		protected := uninstall.Protected(a.BundleID)
		dto := AppDTO{
			Name:      a.Name,
			Path:      a.Path,
			BundleID:  a.BundleID,
			Version:   a.Version,
			Running:   a.Running,
			Protected: protected,
		}
		// 残留预发现：保护应用与运行中的应用不浪费 IO（前者不可卸载，后者会被拒绝）。
		if !protected && !a.Running {
			for _, l := range uninstall.FindLeftovers(a) {
				dto.Leftovers = append(dto.Leftovers, LeftoverDTO{Path: l.Path, Location: l.Location, Kind: l.Kind})
			}
		}
		out = append(out, dto)
	}
	return AppListDTO{Apps: out}
}

// Size 统计一个应用（或残留路径）的大小，前端按需调用。
func (s *UninstallService) Size(path string) int64 {
	if s.Settings == nil || !SettingBool(s.Settings, "sysmaintUninstall") {
		return 0
	}
	return uninstall.StatSize(path)
}

// Uninstall 卸载一个应用：本体 + 用户勾选的残留逐项进回收站。
// 运行中的应用、保护名单内的应用、清单外的路径一律拒绝（fail-closed）。
func (s *UninstallService) Uninstall(appPath string, leftoverPaths []string) UninstallResultDTO {
	result := UninstallResultDTO{TaskID: newTaskID(), Items: []UninstallItemDTO{}}
	if s.Settings == nil || !SettingBool(s.Settings, "sysmaintUninstall") {
		result.Items = append(result.Items, UninstallItemDTO{Status: "failed", Note: "应用卸载未启用"})
		result.FailedCount++
		return result
	}

	// 目标必须在清单内（清单外路径拒绝，对齐 skills 语义）。
	apps, err := uninstall.InstalledApps()
	if err != nil {
		result.Items = append(result.Items, UninstallItemDTO{Status: "failed", Note: "无法获取应用清单"})
		result.FailedCount++
		return result
	}
	var target *uninstall.App
	for i := range apps {
		if apps[i].Path == appPath {
			target = &apps[i]
			break
		}
	}
	if target == nil {
		result.Items = append(result.Items, UninstallItemDTO{Path: appPath, Status: "failed", Note: "应用不在清单中，拒绝操作"})
		result.FailedCount++
		return result
	}
	if target.Running {
		result.Items = append(result.Items, UninstallItemDTO{Path: appPath, Status: "failed", Note: "应用正在运行，请先退出"})
		result.FailedCount++
		return result
	}
	if uninstall.Protected(target.BundleID) {
		result.Items = append(result.Items, UninstallItemDTO{Path: appPath, Status: "failed", Note: "受保护应用不可卸载"})
		result.FailedCount++
		return result
	}

	// 残留路径必须在预发现结果内（不能接受任意前端传参）。
	discovered := map[string]bool{}
	for _, l := range uninstall.FindLeftovers(*target) {
		discovered[l.Path] = true
	}
	var validLeftovers []string
	for _, p := range leftoverPaths {
		if discovered[p] {
			validLeftovers = append(validLeftovers, p)
		} else {
			result.Items = append(result.Items, UninstallItemDTO{Path: p, Status: "skipped", Note: "路径不在残留发现结果中"})
			result.SkippedCount++
		}
	}

	// 回收站可用性整体闸门（与主清理一致）。
	if t := trash.New(); !t.Available() {
		result.Items = append(result.Items, UninstallItemDTO{Status: "failed", Note: "回收站不可用，已拒绝执行"})
		result.FailedCount += 1 + len(validLeftovers)
		return result
	}

	// 构造候选并逐项执行（本体优先，随后残留）。
	cands := []scan.Candidate{appCandidate(*target)}
	for _, p := range validLeftovers {
		cands = append(cands, leftoverCandidate(p))
	}
	var allResults []clean.Result
	var freed int64
	for _, c := range cands {
		results := s.executor.Execute(s.ctx, []scan.Candidate{c}, false, clean.MethodTrash)
		r := results[0]
		allResults = append(allResults, r)
		if r.Err != nil {
			result.FailedCount++
			result.Items = append(result.Items, UninstallItemDTO{Path: c.Paths[0], Name: c.Name, Status: "failed", Note: r.Err.Error()})
			continue
		}
		for _, sk := range r.Skipped {
			result.SkippedCount++
			result.Items = append(result.Items, UninstallItemDTO{Path: sk.Path, Name: c.Name, Status: "skipped", Note: sk.Reason})
		}
		if len(r.Moved) > 0 {
			result.DeletedCount += len(r.Moved)
			freed += r.FreedBytes
			result.Items = append(result.Items, UninstallItemDTO{Path: c.Paths[0], Name: c.Name, Status: "deleted"})
		}
	}
	result.Reclaimed = freed
	result.Undoable = result.DeletedCount > 0

	s.mu.Lock()
	s.taskRuns[result.TaskID] = allResults
	s.mu.Unlock()
	return result
}

// Undo 从回收站还原一次卸载（与 skills 同款）。
func (s *UninstallService) Undo(taskID string) bool {
	s.mu.Lock()
	results, ok := s.taskRuns[taskID]
	s.mu.Unlock()
	if !ok {
		return false
	}
	rep := s.executor.Undo(results)
	return rep != nil && len(rep.Failed) == 0
}

// appCandidate 把应用本体包装成 clean 管线候选（risk confirm：卸载是用户显式
// 勾选的破坏性操作，绝不预选）。
func appCandidate(a uninstall.App) scan.Candidate {
	return scan.Candidate{
		RuleID:      "uninstall:" + a.BundleID,
		Name:        a.Name,
		Risk:        "confirm",
		Kind:        "app",
		Category:    "other",
		Paths:       []string{a.Path},
		Regenerable: false,
		Impact:      "应用本体。移除后需重新安装才能使用；可从回收站还原",
		Identity:    []identity.FileIdentity{identity.Capture(a.Path)},
	}
}

// leftoverCandidate 把一条残留包装成 clean 管线候选。
func leftoverCandidate(path string) scan.Candidate {
	name := filepath.Base(path)
	return scan.Candidate{
		RuleID:      "uninstall-leftover:" + name,
		Name:        name,
		Risk:        "confirm",
		Kind:        "app-leftover",
		Category:    "other",
		Paths:       []string{path},
		Regenerable: false,
		Impact:      "应用残留。移除后该应用的本地数据不再保留；可从回收站还原",
		Identity:    []identity.FileIdentity{identity.Capture(path)},
	}
}

// 保底引用（strings 供未来扩展）。
var _ = strings.TrimSpace
