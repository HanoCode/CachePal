package services

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/HanoCode/CachePal/internal/core/guard"
	"github.com/HanoCode/CachePal/internal/core/sysmaint/process"
)

// ProcessDTO 是一条进程清单项（下划线命名与前端 settings/DTO 惯例一致）。
type ProcessDTO struct {
	PID       int32   `json:"pid"`
	PPID      int32   `json:"ppid"`
	Name      string  `json:"name"`
	Command   string  `json:"command"`
	CPU       float64 `json:"cpu"`
	RSSBytes  int64   `json:"rssBytes"`
	StartTime string  `json:"startTime"`
	User      string  `json:"user"`
	// AgentID 命中的 agent 标识（如 claude/ollama）；空表示非 AI agent 进程。
	// 前端据此在结束前展示额外确认（guard 联动提示）。
	AgentID string `json:"agentId,omitempty"`
	Agent   string `json:"agent,omitempty"`
}

// ProcessListDTO 是清单响应；Denied 说明开关未启用（fail-closed，不给数据）。
type ProcessListDTO struct {
	Denied  bool         `json:"denied"`
	Current string       `json:"current"` // 当前用户名，供前端标注「自己」
	Items   []ProcessDTO `json:"items"`
}

// KillOutcomeDTO 是结束动作结果；字段对齐 process.KillResult 并附加需要
// 二次确认时的 agent 信息（NeedsConfirm=true 时前端弹层，确认后带 force 重试）。
type KillOutcomeDTO struct {
	Outcome      string `json:"outcome"`
	Message      string `json:"message"`
	NeedsConfirm bool   `json:"needsConfirm"`
	AgentID      string `json:"agentId,omitempty"`
	Agent        string `json:"agent,omitempty"`
}

// ProcessService 提供进程清单与结束能力（系统维护模块 M2）。
// 开关 sysmaintProcess 默认关；关闭时 List/Kill 一律 Denied，不泄露进程信息。
//
// guard 联动说明：agent 进程识别直接用 guard.Builtins() 的静态名单
// （agentProcessNames），不实例化 Guard——TaskService 已有一个 30s 轮询的
// guard 实例做 veto，这里再起一个只会重复轮询进程表。
type ProcessService struct {
	Settings *SettingsService
	// listerFn 可测试注入；nil 时用 DefaultLister()。
	listerFn func() process.Lister
}

// lister 返回进程枚举器（经 DefaultLister 取平台实现，services 层不引用
// 平台专属类型；测试注入 listerFn 替换）。
func (s *ProcessService) lister() process.Lister {
	if s.listerFn != nil {
		return s.listerFn()
	}
	return process.DefaultLister()
}

// List 返回当前进程清单，按 CPU 降序（清单页默认关注高占用项）。
func (s *ProcessService) List() ProcessListDTO {
	if s.Settings == nil || !SettingBool(s.Settings, "sysmaintProcess") {
		return ProcessListDTO{Denied: true}
	}
	infos, err := s.lister().List()
	if err != nil {
		return ProcessListDTO{Current: s.lister().CurrentUser(), Items: []ProcessDTO{}}
	}
	current := s.lister().CurrentUser()
	agentNames := agentProcessNames()
	items := make([]ProcessDTO, 0, len(infos))
	for _, in := range infos {
		dto := ProcessDTO{
			PID:       in.PID,
			PPID:      in.PPID,
			Name:      in.Name(),
			Command:   in.Command,
			CPU:       in.CPU,
			RSSBytes:  in.RSS,
			StartTime: in.StartTime,
			User:      in.User,
		}
		// guard 名单命中：标记 agent 归属，供结束前额外确认。
		if id, name, ok := matchAgent(dto.Name, agentNames); ok {
			dto.AgentID = id
			dto.Agent = name
		}
		items = append(items, dto)
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].CPU > items[j].CPU })
	return ProcessListDTO{Current: current, Items: items}
}

// Kill 结束一个进程。AI agent 进程（guard 名单命中）默认返回 NeedsConfirm，
// 前端确认后带 force=true 重试；他人进程 / 自身 / 失败直接返回结果。
func (s *ProcessService) Kill(pid int32, force bool) KillOutcomeDTO {
	if s.Settings == nil || !SettingBool(s.Settings, "sysmaintProcess") {
		return KillOutcomeDTO{Outcome: string(process.KillDenied), Message: "进程管理未启用"}
	}
	// 从清单取属主：清单里查不到的目标拒绝（避免误信前端传参）。
	current := s.lister().CurrentUser()
	infos, err := s.lister().List()
	if err != nil {
		return KillOutcomeDTO{Outcome: string(process.KillFailed), Message: "无法获取进程清单"}
	}
	var target *process.Info
	for i := range infos {
		if infos[i].PID == pid {
			target = &infos[i]
			break
		}
	}
	if target == nil {
		return KillOutcomeDTO{Outcome: string(process.KillNotFound), Message: "进程不存在或已退出"}
	}
	// guard 联动：agent 进程未经确认不放行（NeedsConfirm，非直接拒绝）。
	if !force {
		if id, name, ok := matchAgent(target.Name(), agentProcessNames()); ok {
			return KillOutcomeDTO{
				Outcome:      string(process.KillDenied),
				Message:      fmt.Sprintf("%s 正在运行；清理依赖它的进程，结束前请确认", name),
				NeedsConfirm: true,
				AgentID:      id,
				Agent:        name,
			}
		}
	}
	res := process.KillUser(process.KillRequest{PID: pid, User: target.User}, current)
	return KillOutcomeDTO{
		Outcome: string(res.Outcome),
		Message: res.Message,
	}
}

// agentProcName 是 guard 名单的单条映射。
type agentProcName struct {
	ID    string
	Name  string
	Procs []string
}

// agentProcessNames 返回 guard.Builtins 的进程名映射（每次调用现取，
// 与 guard veto 同源，不缓存）。
func agentProcessNames() []agentProcName {
	out := make([]agentProcName, 0, 8)
	for _, a := range guard.Builtins() {
		out = append(out, agentProcName{ID: a.ID, Name: a.Name, Procs: a.Processes})
	}
	return out
}

// matchAgent 按进程名匹配 agent；返回 agent ID 与显示名。
func matchAgent(procName string, agents []agentProcName) (string, string, bool) {
	for _, a := range agents {
		if process.AgentMatch(procName, a.Procs) {
			return a.ID, a.Name, true
		}
	}
	return "", "", false
}

// 保留 strconv / strings 引用（windowsUser 兼容与后续扩展使用）。
var (
	_ = strconv.Itoa
	_ = strings.TrimSpace
)
