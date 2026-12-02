package guard

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
)

// defaultInterval 是后台检测的默认间隔。
const defaultInterval = 60 * time.Second

// AgentState 是某个 agent 在一次检测中的状态。
type AgentState struct {
	ID        string
	Name      string
	RuleIDs   []string
	Installed bool
	Running   bool
	// MatchedProcesses 记录命中的进程名，供 UI 展示「请先退出 X」。
	MatchedProcesses []string
}

// Status 是一次完整检测的结果。
type Status struct {
	CheckedAt time.Time
	Agents    []AgentState
}

// Config 配置 Guard。零值字段由 New 填充默认值。
type Config struct {
	Agents   []Agent       // 要守护的 agent，默认 Builtins()
	Lister   Lister        // 进程枚举，默认 SystemLister{}
	Env      Env           // 安装检测环境，默认 DefaultEnv()
	Interval time.Duration // 后台检测间隔，默认 60s；删除否决仍使用独立的 2s 新鲜度上限
}

// Guard 检测 agent 运行状态，并为清理提供否决依据。
type Guard struct {
	cfg Config

	mu     sync.RWMutex
	last   Status
	cancel context.CancelFunc
	done   chan struct{}
}

// New 构造 Guard，并为零值字段填充默认值。
func New(cfg Config) *Guard {
	if cfg.Agents == nil {
		cfg.Agents = Builtins()
	}
	if cfg.Lister == nil {
		cfg.Lister = SystemLister{}
	}
	d := DefaultEnv()
	if cfg.Env.Home == "" {
		cfg.Env.Home = d.Home
	}
	if cfg.Env.Exists == nil {
		cfg.Env.Exists = d.Exists
	}
	if cfg.Env.LookPath == nil {
		cfg.Env.LookPath = d.LookPath
	}
	if cfg.Interval <= 0 {
		cfg.Interval = defaultInterval
	}
	return &Guard{cfg: cfg}
}

// agentCommandHints 是命令行中足以确认 agent 自身的保守片段。只匹配明确
// 的安装/模块路径，不让任意含 "cursor" 的进程被误判。
var agentCommandHints = map[string][]string{
	"claude": {"claude-code", "/claude", "@anthropic-ai/claude"},
	"codex":  {"codex", "@openai/codex"},
	"cursor": {"cursor", "@cursor"},
	"ollama": {"ollama"},
}

func commandMatchesAgent(processName, commandLine, agentID string) bool {
	name := strings.ToLower(processName)
	hints := agentCommandHints[strings.ToLower(agentID)]
	// 解释器/Node 进程：只有命令行明确指向 agent 模块时才算。
	for _, hint := range hints {
		if strings.Contains(commandLine, hint) {
			return true
		}
	}
	// 兜底：进程名本身是 agent（不受 .exe 影响，Windows 解析时已去后缀）。
	return name != "" && name == strings.ToLower(agentID)
}

// Check 执行一次完整检测：枚举进程、比对 agent 进程名、检测安装状态，并刷新 LastStatus。
// 进程枚举失败时返回错误且不更新缓存。
func (g *Guard) Check(ctx context.Context) (Status, error) {
	names, err := g.cfg.Lister.Running(ctx)
	if err != nil {
		return Status{}, fmt.Errorf("进程检测失败: %w", err)
	}
	running := make(map[string]bool, len(names))
	for _, n := range names {
		running[strings.ToLower(n)] = true
	}
	// 任务包装启动的 agent（如 `node .../claude-code/cli.js`）进程名为 node，
	// 只有在完整命令行中才能识别；普通进程仍优先按名称匹配。
	commandLines := map[string]string{}
	if cl, ok := g.cfg.Lister.(CommandLineLister); ok {
		commandLines, err = cl.RunningCommandLines(ctx)
		if err != nil {
			return Status{}, fmt.Errorf("进程命令行检测失败: %w", err)
		}
	}

	st := Status{CheckedAt: time.Now(), Agents: make([]AgentState, 0, len(g.cfg.Agents))}
	for _, a := range g.cfg.Agents {
		s := AgentState{
			ID:        a.ID,
			Name:      a.Name,
			RuleIDs:   a.RuleIDs,
			Installed: a.Installed(g.cfg.Env),
		}
		for _, p := range a.Processes {
			if running[strings.ToLower(p)] {
				s.MatchedProcesses = append(s.MatchedProcesses, p)
				continue
			}
			for cmdName, cmd := range commandLines {
				if commandMatchesAgent(strings.ToLower(p), strings.ToLower(cmd), a.ID) {
					s.MatchedProcesses = append(s.MatchedProcesses, cmdName)
				}
			}
		}
		s.Running = len(s.MatchedProcesses) > 0
		st.Agents = append(st.Agents, s)
	}

	g.mu.Lock()
	g.last = st
	g.mu.Unlock()
	return st, nil
}

// LastStatus 返回最近一次检测的缓存结果；从未检测过则 CheckedAt 为零值。
func (g *Guard) LastStatus() Status {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.last
}

// vetoCacheTTL 是 Veto 复用进程快照的最长时长。
// 同一次 Execute 内的多个候选项共享一次进程枚举，避免每项都执行一次 ps/tasklist。
const vetoCacheTTL = 2 * time.Second

// Veto 判断清理规则 ruleID 是否归属于一个正在运行的 agent。
// 复用不超过 vetoCacheTTL 的进程快照；快照过期或从未检测时现查。
// 查询失败时拒绝清理（fail-closed）。
// 返回非 nil 即应跳过该候选项，错误信息可直接展示给用户。
func (g *Guard) Veto(ctx context.Context, ruleID string) error {
	st, err := g.snapshot(ctx)
	if err != nil {
		return fmt.Errorf("无法确认 agent 是否在运行，已拒绝清理 %s: %w", ruleID, err)
	}
	for _, a := range st.Agents {
		if !a.Running || !contains(a.RuleIDs, ruleID) {
			continue
		}
		return fmt.Errorf("%s 正在运行（进程 %s），请先退出后再清理", a.Name, strings.Join(a.MatchedProcesses, ", "))
	}
	return nil
}

// snapshot 返回不超过 vetoCacheTTL 的进程快照；过期则重新检测。
// 检测失败时返回错误，调用方据此 fail-closed。
func (g *Guard) snapshot(ctx context.Context) (Status, error) {
	g.mu.RLock()
	last := g.last
	g.mu.RUnlock()
	if !last.CheckedAt.IsZero() && time.Since(last.CheckedAt) < vetoCacheTTL {
		return last, nil
	}
	return g.Check(ctx)
}

// Start 启动后台周期检测。重复调用为 no-op。
func (g *Guard) Start(ctx context.Context) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.cancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	g.cancel = cancel
	g.done = done
	go g.loop(ctx, done)
}

// Stop 停止后台检测并等待循环退出。未启动或重复调用均安全。
func (g *Guard) Stop() {
	g.mu.Lock()
	cancel, done := g.cancel, g.done
	g.cancel, g.done = nil, nil
	g.mu.Unlock()
	if cancel == nil {
		return
	}
	cancel()
	<-done
}

// loop 启动后立即检测一次，之后按 Interval 周期检测，直到 ctx 取消。
func (g *Guard) loop(ctx context.Context, done chan struct{}) {
	defer close(done)
	ticker := time.NewTicker(g.cfg.Interval)
	defer ticker.Stop()
	_, _ = g.Check(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_, _ = g.Check(ctx)
		}
	}
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
