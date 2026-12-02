package services

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/HanoCode/CachePal/internal/core/sysmaint/process"
)

// fakeProcLister 注入固定进程清单，验证 ProcessService 的 deny/guard/kill 判定。
type fakeProcLister struct {
	infos   []process.Info
	current string
}

func (f fakeProcLister) List() ([]process.Info, error) { return f.infos, nil }
func (f fakeProcLister) CurrentUser() string           { return f.current }

func newTestProcessService(t *testing.T, enabled bool) *ProcessService {
	t.Helper()
	ss := &SettingsService{path: filepath.Join(t.TempDir(), "settings.json")}
	st := ss.DefaultSettings()
	st.SysmaintProcess = enabled
	if msg := ss.SaveSettings(st); msg != "" {
		t.Fatalf("SaveSettings: %s", msg)
	}
	return &ProcessService{Settings: ss}
}

func TestProcessListDeniedWhenDisabled(t *testing.T) {
	svc := newTestProcessService(t, false)
	got := svc.List(1, 25, "")
	if !got.Denied || len(got.Items) != 0 {
		t.Errorf("disabled List = %+v, want denied with no items", got)
	}
	// Kill 同样 fail-closed。
	if res := svc.Kill(123, false); res.Outcome != "denied" {
		t.Errorf("disabled Kill = %+v, want denied", res)
	}
}

func TestProcessListReportsEnumerationError(t *testing.T) {
	svc := newTestProcessService(t, true)
	svc.listerFn = func() process.Lister {
		return failingProcLister{}
	}
	got := svc.List(1, 25, "")
	if got.Error == "" || len(got.Items) != 0 {
		t.Fatalf("failed List = %+v, want an explicit error and empty items", got)
	}
}

type failingProcLister struct{}

func (failingProcLister) List() ([]process.Info, error) { return nil, fmt.Errorf("ps unavailable") }
func (failingProcLister) CurrentUser() string           { return "bws" }

type countingProcLister struct {
	count   *int
	current string
	infos   []process.Info
}

func (l countingProcLister) List() ([]process.Info, error) {
	*l.count++
	return l.infos, nil
}
func (l countingProcLister) CurrentUser() string { return l.current }

func TestProcessListReusesShortLivedSnapshot(t *testing.T) {
	svc := newTestProcessService(t, true)
	count := 0
	svc.listerFn = func() process.Lister {
		return countingProcLister{count: &count, current: "bws", infos: []process.Info{{PID: 1, Command: "vim", User: "bws"}}}
	}
	_ = svc.List(1, 25, "")
	_ = svc.List(2, 25, "")
	if count != 1 {
		t.Fatalf("process enumeration count = %d, want 1 within cache TTL", count)
	}
}

func TestProcessListMarksAgent(t *testing.T) {
	svc := newTestProcessService(t, true)
	svc.listerFn = func() process.Lister {
		return fakeProcLister{
			current: "bws",
			infos: []process.Info{
				{PID: 1, Command: "/usr/local/bin/claude --model opus", CPU: 8.5, User: "bws"},
				{PID: 2, Command: "/usr/sbin/distnoted", CPU: 0.1, User: "bws"},
				{PID: 3, Command: "ollama serve", CPU: 3.0, User: "root"},
			},
		}
	}
	got := svc.List(1, 25, "")
	if got.Denied || len(got.Items) != 3 {
		t.Fatalf("List = %+v, want 3 items", got)
	}
	// 按 CPU 降序：claude(8.5) → ollama(3.0) → distnoted(0.1)。
	if got.Items[0].Name != "claude" || got.Items[0].AgentID != "claude" {
		t.Errorf("top item = %+v, want claude with agentId", got.Items[0])
	}
	if got.Items[1].Name != "ollama" || got.Items[1].AgentID != "ollama" {
		t.Errorf("second item = %+v, want ollama marked", got.Items[1])
	}
	if got.Items[2].AgentID != "" {
		t.Errorf("distnoted should not be marked as agent: %+v", got.Items[2])
	}
	if got.Current != "bws" {
		t.Errorf("current user = %q, want bws", got.Current)
	}
}

func TestProcessListPortPrefixFilter(t *testing.T) {
	svc := newTestProcessService(t, true)
	svc.listerFn = func() process.Lister {
		return fakeProcLister{
			current: "bws",
			infos: []process.Info{
				{PID: 101, Command: "/usr/bin/node server.js", User: "bws", Ports: []int{3000, 5173}},
				{PID: 202, Command: "/usr/bin/python api.py", User: "bws", Ports: []int{8000}},
				{PID: 303, Command: "/usr/bin/vim", User: "bws"},
			},
		}
	}
	got := svc.List(1, 25, "port:5173")
	if len(got.Items) != 1 || got.Items[0].PID != 101 {
		t.Fatalf("port filter = %+v, want only PID 101", got.Items)
	}
	if len(got.Items[0].Ports) != 2 || got.Items[0].Ports[0] != 3000 || got.Items[0].Ports[1] != 5173 {
		t.Errorf("ports in DTO = %v, want [3000 5173]", got.Items[0].Ports)
	}
	// 未带前缀时仍按名称/PID 文本过滤，端口数字不参与。
	got = svc.List(1, 25, "vim")
	if len(got.Items) != 1 || got.Items[0].PID != 303 {
		t.Errorf("name filter = %+v, want only PID 303", got.Items)
	}
}

func TestProcessKillGuardConfirmFlow(t *testing.T) {
	svc := newTestProcessService(t, true)
	svc.listerFn = func() process.Lister {
		return fakeProcLister{
			current: "bws",
			infos: []process.Info{
				{PID: 100, Command: "/usr/local/bin/claude", User: "bws"},
				{PID: 200, Command: "/usr/bin/vim", User: "bws"},
				{PID: 300, Command: "ollama serve", User: "root"},
			},
		}
	}
	// agent 进程：第一次 → NeedsConfirm；force 后 → 真正执行（fake 场景里
	// claude 不真实存在，KillUser 会走 not_found，但这验证的是 force 放行路径）。
	res := svc.Kill(100, false)
	if !res.NeedsConfirm || res.AgentID != "claude" {
		t.Errorf("agent kill w/o force = %+v, want NeedsConfirm claude", res)
	}
	res = svc.Kill(100, true)
	if res.NeedsConfirm {
		t.Errorf("forced kill should not re-ask confirm: %+v", res)
	}
	// 他人进程（ollama 以 root 运行）：直接 denied，无需确认（force 也不放行系统调用——
	// KillUser 内部属主判定兜底）。
	res = svc.Kill(300, true)
	if res.NeedsConfirm {
		t.Errorf("other-user agent kill should deny directly, not confirm: %+v", res)
	}
	// 普通进程不在清单：not_found。
	res = svc.Kill(99999, false)
	if res.Outcome != string(process.KillNotFound) {
		t.Errorf("missing pid = %+v, want not_found", res)
	}
}

func TestMatchAgentHelpers(t *testing.T) {
	agents := agentProcessNames()
	if len(agents) == 0 {
		t.Fatal("guard.Builtins returned empty list")
	}
	id, name, ok := matchAgent("Claude", agents)
	if !ok || id != "claude" || name == "" {
		t.Errorf("matchAgent(Claude) = %q %q %v", id, name, ok)
	}
	if _, _, ok := matchAgent("cachePal", agents); ok {
		t.Error("CachePal itself must not be marked as agent")
	}
}
