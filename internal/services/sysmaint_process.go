package services

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/HanoCode/CachePal/internal/core/executil"
	"github.com/HanoCode/CachePal/internal/core/guard"
	"github.com/HanoCode/CachePal/internal/core/sysmaint/process"
)

// ProcessDTO 是一条进程清单项（下划线命名与前端 settings/DTO 惯例一致）。
type ProcessDTO struct {
	PID         int32   `json:"pid"`
	PPID        int32   `json:"ppid"`
	Name        string  `json:"name"`
	Command     string  `json:"command"`
	CPU         float64 `json:"cpu"`
	RSSBytes    int64   `json:"rssBytes"`
	StartTime   string  `json:"startTime"`
	User        string  `json:"user"`
	Ports       []int   `json:"ports"`
	AppName     string  `json:"appName,omitempty"`
	IconDataURL string  `json:"iconDataUrl,omitempty"`
	// AgentID 命中的 agent 标识（如 claude/ollama）；空表示非 AI agent 进程。
	// 前端据此在结束前展示额外确认（guard 联动提示）。
	AgentID string `json:"agentId,omitempty"`
	Agent   string `json:"agent,omitempty"`
}

// ProcessListDTO 是清单响应；Denied 说明开关未启用（fail-closed，不给数据）。
type ProcessListDTO struct {
	Denied   bool         `json:"denied"`
	Current  string       `json:"current"` // 当前用户名，供前端标注「自己」
	Items    []ProcessDTO `json:"items"`
	Error    string       `json:"error,omitempty"`
	Page     int          `json:"page"`
	PageSize int          `json:"pageSize"`
	Total    int          `json:"total"`
	Pages    int          `json:"pages"`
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
	mu       sync.Mutex
	cache    processListCache
}

type processListCache struct {
	At      time.Time
	Current string
	Items   []ProcessDTO
}

const processListCacheTTL = 5 * time.Second

// lister 返回进程枚举器（经 DefaultLister 取平台实现，services 层不引用
// 平台专属类型；测试注入 listerFn 替换）。
func (s *ProcessService) lister() process.Lister {
	if s.listerFn != nil {
		return s.listerFn()
	}
	return process.DefaultLister()
}

// List 返回当前进程清单，按 CPU 降序（清单页默认关注高占用项）。
func (s *ProcessService) List(page int, pageSize int, query string) ProcessListDTO {
	if s.Settings == nil || !SettingBool(s.Settings, "sysmaintProcess") {
		return ProcessListDTO{Denied: true}
	}
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 25
	}
	current, items, err := s.snapshot()
	if err != nil {
		// 枚举失败不能伪装成「没有进程」，否则用户无法区分空结果与系统权限/命令故障。
		return ProcessListDTO{Current: current, Items: []ProcessDTO{}, Error: "读取进程清单失败: " + err.Error(), Page: 1, PageSize: pageSize}
	}
	items = append([]ProcessDTO(nil), items...)
	sort.SliceStable(items, func(i, j int) bool { return items[i].CPU > items[j].CPU })
	q := strings.ToLower(strings.TrimSpace(query))
	if strings.HasPrefix(q, "port:") {
		// 端口过滤走独立的监听端口字段，不误命中 PID 或命令行里的数字。
		want := strings.TrimSpace(strings.TrimPrefix(q, "port:"))
		filtered := items[:0]
		for _, item := range items {
			for _, p := range item.Ports {
				if strconv.Itoa(p) == want {
					filtered = append(filtered, item)
					break
				}
			}
		}
		items = filtered
	} else if q != "" {
		filtered := items[:0]
		for _, item := range items {
			if strings.Contains(strings.ToLower(item.Name), q) || strings.Contains(strings.ToLower(item.Command), q) || strings.Contains(strconv.Itoa(int(item.PID)), q) {
				filtered = append(filtered, item)
			}
		}
		items = filtered
	}
	total := len(items)
	pages := (total + pageSize - 1) / pageSize
	if pages == 0 {
		pages = 1
	}
	if page > pages {
		page = pages
	}
	start := (page - 1) * pageSize
	if start > total {
		start = total
	}
	end := start + pageSize
	if end > total {
		end = total
	}
	return ProcessListDTO{Current: current, Items: items[start:end], Page: page, PageSize: pageSize, Total: total, Pages: pages}
}

func (s *ProcessService) snapshot() (string, []ProcessDTO, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Since(s.cache.At) < processListCacheTTL && s.cache.Items != nil {
		return s.cache.Current, s.cache.Items, nil
	}
	lister := s.lister()
	infos, err := lister.List()
	current := lister.CurrentUser()
	if err != nil {
		return current, nil, err
	}
	agentNames := agentProcessNames()
	items := make([]ProcessDTO, 0, len(infos))
	for _, in := range infos {
		dto := ProcessDTO{PID: in.PID, PPID: in.PPID, Name: in.Name(), Command: in.Command, CPU: in.CPU, RSSBytes: in.RSS, StartTime: in.StartTime, User: in.User, Ports: in.Ports, AppName: in.Name(), IconDataURL: processIcon(in.Command)}
		if id, name, ok := matchAgent(dto.Name, agentNames); ok {
			dto.AgentID = id
			dto.Agent = name
		}
		items = append(items, dto)
	}
	s.cache = processListCache{At: time.Now(), Current: current, Items: items}
	return current, items, nil
}

// processIcon 只在 macOS 应用命令明确指向 .app 时读取其图标；其他平台或
// 无法解析时返回空值，由前端显示首字母占位图。输出限制为小尺寸 PNG。
func processIcon(command string) string {
	if filepath.Separator != '/' {
		return ""
	}
	first := strings.Fields(command)
	if len(first) == 0 {
		return ""
	}
	app := first[0]
	if i := strings.Index(app, ".app/"); i >= 0 {
		app = app[:i+4]
	}
	if !strings.HasSuffix(app, ".app") {
		return ""
	}
	entries, err := os.ReadDir(filepath.Join(app, "Contents", "Resources"))
	if err != nil {
		return ""
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".icns") {
			continue
		}
		tmp, err := os.CreateTemp("", "cachepal-process-icon-*.png")
		if err != nil {
			continue
		}
		tmpPath := tmp.Name()
		_ = tmp.Close()
		_, err = executil.Run(context.Background(), 15*time.Second, "sips", "-s", "format", "png", "--resampleHeightWidth", "64", "64", filepath.Join(app, "Contents", "Resources", entry.Name()), "--out", tmpPath)
		data, readErr := os.ReadFile(tmpPath)
		_ = os.Remove(tmpPath)
		if err == nil && readErr == nil && len(data) > 0 && len(data) <= 128*1024 {
			return "data:image/png;base64," + base64.StdEncoding.EncodeToString(data)
		}
	}
	return ""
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
