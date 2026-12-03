// Package process 提供进程清单与结束进程能力（系统维护模块，docs/sysmaint-design.md §3.2）。
//
// 设计要点：
//   - 信息全部来自 ps / tasklist 与 lsof / netstat，只读；结束仅限当前用户进程，他人进程直接拒绝。
//   - 与 guard 联动：结束 AI agent 进程时由调用方（services 层）额外确认，
//     core 层只提供进程名匹配判断，不做 veto 决策（风险语义不在本层）。
//   - 平台差异用 build tag 分文件；解析失败的字段留空，不整行丢弃。
package process

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/HanoCode/CachePal/internal/core/procmon"

	"github.com/HanoCode/CachePal/internal/core/executil"
)

// Info 是一个正在运行的进程（字段对齐 dsh ProcessService.RunningProcess）。
type Info struct {
	PID       int32
	PPID      int32
	CPU       float64 // ps pcpu 原样
	RSS       int64   // 字节（ps rss KB * 1024）
	StartTime string  // ps etime 原样（如 "3-02:11:45"），展示用
	Command   string  // 完整 args，供「如何启动」展示
	User      string  // 属主用户名；空表示未知（未取到不阻塞清单）
	Ports     []int   // 监听端口（去重升序）；端口查询失败时为空，不阻塞清单
}

// Name 返回进程名：Command 第一个 token 的 basename，与 dsh 一致。
// Command 为空时退化为 PID 字符串，保证列表渲染不空。
func (i Info) Name() string {
	trimmed := strings.TrimSpace(i.Command)
	if trimmed == "" {
		return strconv.Itoa(int(i.PID))
	}
	first := strings.SplitN(trimmed, " ", 2)[0]
	return filepath.Base(strings.TrimSuffix(first, ":"))
}

// Lister 抽象进程枚举与属主查询，便于测试注入。
type Lister interface {
	// List 返回当前用户可见的进程清单（解析失败的行跳过，不返回错误给整批）。
	List() ([]Info, error)
	// CurrentUser 返回当前属主名，用于「仅允许结束当前用户进程」判定；
	// 取不到时返回空串，届时 Kill 走保守路径（见 Kill 判定）。
	CurrentUser() string
}

// DefaultLister 返回当前平台的默认枚举器（Unix 用 ps，Windows 用 tasklist）。
// services 层只能经此取实例，不能直接引用平台专属类型，避免破坏交叉编译。
func DefaultLister() Lister { return defaultLister() }

// fillPorts 查询平台监听端口并聚合到进程清单。端口查询失败（命令缺失或
// 权限不足）时静默跳过：进程列表本身必须可用，与 procmon 的容错策略一致。
func fillPorts(infos []Info, command []string) {
	if len(command) == 0 {
		return
	}
	out, err := executil.Run(context.Background(), 15*time.Second, command[0], command[1:]...)
	if err != nil {
		return
	}
	byPID := portsByPID(out)
	for i := range infos {
		if ports, ok := byPID[infos[i].PID]; ok {
			infos[i].Ports = ports
		}
	}
}

// portsByPID 把 lsof / netstat 输出按 PID 聚合为去重升序的端口列表。
// 同一端口的 IPv4/IPv6 两条监听记录只保留一个。
func portsByPID(out []byte) map[int32][]int {
	byPID := make(map[int32][]int)
	seen := make(map[int32]map[int]bool)
	for _, owner := range procmon.ParsePorts(out, nil) {
		pid := int32(owner.PID)
		if seen[pid] == nil {
			seen[pid] = make(map[int]bool)
		}
		if seen[pid][owner.Port] {
			continue
		}
		seen[pid][owner.Port] = true
		byPID[pid] = append(byPID[pid], owner.Port)
	}
	for pid := range byPID {
		sort.Ints(byPID[pid])
	}
	return byPID
}

// Kill 符号常量：结束动作的结果分类。
type KillOutcome string

const (
	KillOK         KillOutcome = "ok"
	KillDenied     KillOutcome = "denied"     // 他人进程，直接拒绝
	KillNotFound   KillOutcome = "not_found"  // 进程已退出
	KillFailed     KillOutcome = "failed"     // 系统调用失败（EPERM 等）
	KillOwnCurrent KillOutcome = "own_client" // 目标是 CachePal 自身，拒绝
)

// KillRequest 是一次结束请求；User 为目标进程的属主（来自清单），PID 为目标。
type KillRequest struct {
	PID  int32
	User string
}

// KillResult 是结束动作的结果；OK=false 时 Message 给出用户可见原因。
type KillResult struct {
	Outcome KillOutcome
	Message string
}

// AgentMatch 报告给定进程名是否命中某个 agent 的进程名单
// （复用 guard.Builtins 的名单语义：大小写不敏感精确匹配）。
// services 层在 Kill 前调用它做「结束 AI agent 需额外确认」的提示。
func AgentMatch(procName string, agentNames []string) bool {
	lower := strings.ToLower(strings.TrimSpace(procName))
	if lower == "" {
		return false
	}
	for _, n := range agentNames {
		if strings.ToLower(strings.TrimSpace(n)) == lower {
			return true
		}
	}
	return false
}

// ErrUnsupported 在没有平台实现时返回（如编译期未覆盖的平台）。
var ErrUnsupported = fmt.Errorf("process: not supported on this platform")
