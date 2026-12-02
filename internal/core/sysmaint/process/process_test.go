//go:build !windows

// parsePSLine / KillUser 的 Unix 分支在非 Windows 平台测试；
// Windows 分支经 GOOS=windows go vet 保证编译，运行时行为待实机验证。

package process

import (
	"strings"
	"testing"
)

// TestInfoName 验证进程名提取：完整命令行 → basename；空命令行退化为 PID。
func TestInfoName(t *testing.T) {
	cases := []struct {
		info Info
		want string
	}{
		{Info{PID: 1, Command: "/usr/local/bin/claude --model opus"}, "claude"},
		{Info{PID: 2, Command: "ollama serve"}, "ollama"},
		{Info{PID: 3, Command: "/Applications/Cursor.app/Contents/MacOS/Cursor"}, "Cursor"},
		{Info{PID: 4}, "4"}, // 空 Command 退化为 PID
	}
	for _, c := range cases {
		if got := c.info.Name(); got != c.want {
			t.Errorf("Name() = %q, want %q", got, c.want)
		}
	}
}

// TestAgentMatch 验证大小写不敏感精确匹配与空名拒绝。
// TestPortsByPID 验证 lsof 输出按 PID 聚合、去重并升序。
func TestPortsByPID(t *testing.T) {
	out := `COMMAND PID USER FD TYPE DEVICE SIZE/OFF NODE NAME
ControlCe 646 bws 9u IPv4 0x1 0t0 TCP *:7000 (LISTEN)
ControlCe 646 bws 10u IPv6 0x2 0t0 TCP *:7000 (LISTEN)
node 303 bws 20u IPv4 0x3 0t0 TCP 127.0.0.1:5173 (LISTEN)
node 303 bws 21u IPv4 0x4 0t0 TCP 127.0.0.1:3000 (LISTEN)
`
	got := portsByPID([]byte(out))
	if len(got[646]) != 1 || got[646][0] != 7000 {
		t.Errorf("IPv4/IPv6 duplicate ports = %v, want [7000]", got[646])
	}
	if len(got[303]) != 2 || got[303][0] != 3000 || got[303][1] != 5173 {
		t.Errorf("node ports = %v, want [3000 5173]", got[303])
	}
	if len(got) != 2 {
		t.Errorf("got %d pid entries, want 2", len(got))
	}
}

func TestAgentMatch(t *testing.T) {
	agents := []string{"claude", "Codex", "ollama"}
	if !AgentMatch("Claude", agents) {
		t.Error("Claude should match claude (case-insensitive)")
	}
	if !AgentMatch(" codex ", agents) {
		t.Error("whitespace-trimmed match expected")
	}
	if AgentMatch("claudex", agents) || AgentMatch("", agents) || AgentMatch("node", agents) {
		t.Error("prefix match / empty / non-agent must not match")
	}
}

// fakePSLister 注入固定 ps 输出，验证解析健壮性（异常行跳过、字段解析）。
type fakePSLister struct{ output string }

func (f fakePSLister) List() ([]Info, error) {
	// 复用真实解析逻辑不可行（直接走 exec），因此 fake 走同一 parsePSLine。
	var out []Info
	for _, line := range strings.Split(f.output, "\n") {
		if info, ok := parsePSLine(line); ok {
			out = append(out, info)
		}
	}
	return out, nil
}
func (fakePSLister) CurrentUser() string { return "bws" }

func TestParsePSLine(t *testing.T) {
	// 正常行：user pid ppid pcpu rss etime args
	info, ok := parsePSLine("bws 1234 567 2.5 40960 3-02:11:45 /usr/local/bin/claude --model opus")
	if !ok {
		t.Fatal("valid line rejected")
	}
	if info.User != "bws" || info.PID != 1234 || info.PPID != 567 {
		t.Errorf("ids wrong: %+v", info)
	}
	if info.CPU != 2.5 || info.RSS != 40960*1024 {
		t.Errorf("cpu/rss wrong: %+v", info)
	}
	if info.StartTime != "3-02:11:45" || info.Command != "/usr/local/bin/claude --model opus" {
		t.Errorf("start/cmd wrong: %+v", info)
	}
	// ps 实际输出通常使用多个对齐空格，解析不能依赖单个空格。
	info, ok = parsePSLine("bws    1234  567  2.5  40960  3-02:11:45  /usr/local/bin/claude --model opus")
	if !ok || info.PID != 1234 || info.Command != "/usr/local/bin/claude --model opus" {
		t.Errorf("aligned ps line was not parsed: %+v, ok=%v", info, ok)
	}
	// 表头与异常行必须被跳过。
	if _, ok := parsePSLine("USER PID PPID %CPU RSS ELAPSED COMMAND"); ok {
		t.Error("header line should be skipped")
	}
	if _, ok := parsePSLine(""); ok {
		t.Error("empty line should be skipped")
	}
	if _, ok := parsePSLine("bws notapid notapid x y z cmd"); ok {
		t.Error("non-numeric pid should be skipped")
	}
}

// TestKillDenyNonOwner 验证 KillUser 的属主判定（Unix 实现的纯判定部分）。
func TestKillDenyNonOwner(t *testing.T) {
	// 他人进程：直接拒绝，不发起系统调用。
	res := KillUser(KillRequest{PID: 999, User: "root"}, "bws")
	if res.Outcome != KillDenied {
		t.Errorf("other-user kill = %v, want denied", res.Outcome)
	}
	// 属主未知：保守拒绝。
	res = KillUser(KillRequest{PID: 999, User: ""}, "bws")
	if res.Outcome != KillDenied {
		t.Errorf("unknown owner = %v, want denied", res.Outcome)
	}
	// 当前用户未知：保守拒绝。
	res = KillUser(KillRequest{PID: 999, User: "bws"}, "")
	if res.Outcome != KillDenied {
		t.Errorf("unknown current user = %v, want denied", res.Outcome)
	}
	// 自身 PID：拒绝（用真实 os.Getpid 验证路径可达）。
	self := KillRequest{PID: int32(selfPID()), User: "bws"}
	res = KillUser(self, "bws")
	if res.Outcome != KillOwnCurrent {
		t.Errorf("self kill = %v, want own_client", res.Outcome)
	}
	// 不存在的 PID（属主匹配）：not_found。当前用户 shell 下 10^7 范围内
	// 几乎不可能被占用；若真命中则跳过断言避免环境依赖。
	res = KillUser(KillRequest{PID: 99999999, User: "bws"}, "bws")
	if res.Outcome != KillNotFound && res.Outcome != KillDenied {
		t.Errorf("huge pid kill = %v, want not_found or denied", res.Outcome)
	}
}
