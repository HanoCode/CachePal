package guard

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// fakeLister 注入固定的进程列表或错误，避免测试依赖真实进程表。
type fakeLister struct {
	names []string
	err   error
}

func (f fakeLister) Running(context.Context) ([]string, error) { return f.names, f.err }

// fakeEnv 构造安装检测环境：existing 中列出的路径视为存在，PATH 中一个可执行文件都没有。
func fakeEnv(existing ...string) Env {
	set := make(map[string]bool, len(existing))
	for _, p := range existing {
		set[p] = true
	}
	return Env{
		Home:     "/home/u",
		Exists:   func(p string) bool { return set[p] },
		LookPath: func(string) (string, error) { return "", exec.ErrNotFound },
	}
}

var testAgents = []Agent{
	{ID: "claude", Name: "Claude Code", Processes: []string{"claude"}, Homes: []string{"~/.claude"}, RuleIDs: []string{"agent-claude-logs"}},
	{ID: "ollama", Name: "Ollama", Processes: []string{"ollama"}, Homes: []string{"~/.ollama"}, RuleIDs: []string{"ollama-models"}},
}

func newTestGuard(l Lister, env Env) *Guard {
	return New(Config{Agents: testAgents, Lister: l, Env: env, Interval: 5 * time.Millisecond})
}

// 进程名大小写不敏感匹配，并能正确区分已安装与正在运行。
func TestCheckMatchesAgentProcessCaseInsensitively(t *testing.T) {
	g := newTestGuard(fakeLister{names: []string{"CLAUDE", "Finder"}}, fakeEnv("/home/u/.claude"))
	st, err := g.Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]AgentState{}
	for _, a := range st.Agents {
		byID[a.ID] = a
	}
	if !byID["claude"].Running {
		t.Error("claude 应判定为运行中")
	}
	if !byID["claude"].Installed {
		t.Error("claude 应通过 home 目录判定为已安装")
	}
	if byID["ollama"].Running || byID["ollama"].Installed {
		t.Error("ollama 既未运行也未安装")
	}
}

// 回归：不能用宽泛信号（任意 node/python 进程）判定 agent 在运行。
func TestBroadProcessDoesNotCountAsAgent(t *testing.T) {
	g := newTestGuard(fakeLister{names: []string{"node", "python"}}, fakeEnv())
	st, err := g.Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range st.Agents {
		if a.Running {
			t.Errorf("%s 被误判为运行中", a.ID)
		}
	}
}

// 运行中的 agent 只否决归属于它的规则，不影响其他规则。
func TestVetoBlocksOnlyOwnedRules(t *testing.T) {
	g := newTestGuard(fakeLister{names: []string{"claude"}}, fakeEnv())
	ctx := context.Background()
	if err := g.Veto(ctx, "agent-claude-logs"); err == nil {
		t.Error("claude 运行时应否决 agent-claude-logs")
	}
	if err := g.Veto(ctx, "ollama-models"); err != nil {
		t.Errorf("ollama 未运行，不应否决 ollama-models: %v", err)
	}
	if err := g.Veto(ctx, "npm-cache"); err != nil {
		t.Errorf("无归属 agent 的规则不应被否决: %v", err)
	}
}

// 进程枚举失败时必须拒绝清理（fail-closed），不能默认放行。
func TestVetoFailsClosedOnListerError(t *testing.T) {
	g := newTestGuard(fakeLister{err: errors.New("ps failed")}, fakeEnv())
	if err := g.Veto(context.Background(), "npm-cache"); err == nil {
		t.Error("进程枚举失败时应拒绝清理")
	}
}

func TestParsePSOutputTakesBasename(t *testing.T) {
	got := parsePSOutput([]byte("/Applications/Claude.app/Contents/MacOS/Claude\nollama\n\n"))
	want := "Claude,ollama"
	if strings.Join(got, ",") != want {
		t.Errorf("parsePSOutput = %v, want %s", got, want)
	}
}

func TestParseTasklistCSVStripsExe(t *testing.T) {
	out := []byte("\"claude.exe\",\"1234\",\"Console\",\"1\",\"12,345 K\"\r\n\"Explorer.EXE\",\"88\",\"Console\",\"1\",\"9 K\"\r\n")
	got, err := parseTasklistCSV(out)
	if err != nil {
		t.Fatal(err)
	}
	want := "claude,Explorer"
	if strings.Join(got, ",") != want {
		t.Errorf("parseTasklistCSV = %v, want %s", got, want)
	}
}

// Start/Stop 可重复调用，后台循环至少完成一次检测。
func TestStartStopLifecycle(t *testing.T) {
	g := newTestGuard(fakeLister{names: []string{"ollama"}}, fakeEnv())
	g.Start(context.Background())
	g.Start(context.Background())
	time.Sleep(20 * time.Millisecond)
	g.Stop()
	g.Stop()
	if g.LastStatus().CheckedAt.IsZero() {
		t.Fatal("后台循环从未完成检测")
	}
}

// countingLister 记录进程枚举次数，用于验证快照缓存。
type countingLister struct {
	names []string
	calls int
}

func (c *countingLister) Running(context.Context) ([]string, error) {
	c.calls++
	return c.names, nil
}

// 同一 TTL 内的多次 Veto 只应枚举一次进程；快照过期后应重新枚举。
func TestVetoReusesSnapshotWithinTTL(t *testing.T) {
	l := &countingLister{names: []string{"ollama"}}
	g := newTestGuard(l, fakeEnv())
	ctx := context.Background()
	for i := 0; i < 10; i++ {
		_ = g.Veto(ctx, "ollama-models")
	}
	if l.calls != 1 {
		t.Fatalf("TTL 内枚举次数 = %d, want 1", l.calls)
	}

	g.mu.Lock()
	g.last.CheckedAt = time.Now().Add(-time.Minute)
	g.mu.Unlock()
	_ = g.Veto(ctx, "ollama-models")
	if l.calls != 2 {
		t.Errorf("快照过期后枚举次数 = %d, want 2", l.calls)
	}
}

// 真实系统枚举冒烟测试：至少能拿到一个进程名。
func TestSystemListerReturnsProcesses(t *testing.T) {
	names, err := SystemLister{}.Running(context.Background())
	if err != nil {
		t.Fatalf("SystemLister 失败: %v", err)
	}
	if len(names) == 0 {
		t.Error("系统进程列表为空")
	}
}
