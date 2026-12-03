// Package guard 负责检测 AI agent 是否正在运行，并在清理相关规则前否决清理。
//
// 设计要点：
//   - 只以 agent 自身的进程名作为运行信号（如 claude、Cursor、ollama），
//     不用「存在任意 node 进程」这类宽泛信号，避免误报。
//   - Veto 每次都现查进程表，查询失败即拒绝清理（fail-closed）；
//     后台循环只负责刷新 LastStatus，供 UI 展示，不作为放行依据。
package guard

import (
	"os"
	"strings"

	"github.com/HanoCode/CachePal/internal/core/executil"
)

// Agent 描述一个 AI agent 的运行与安装特征。
type Agent struct {
	ID   string
	Name string

	// Processes 是 agent 自身的进程名（大小写不敏感精确匹配）。
	Processes []string

	// Homes 是 agent 的用户目录（支持 ~ 前缀），存在即视为有安装痕迹。
	Homes []string

	// Binaries 是 PATH 中的可执行文件名。
	Binaries []string

	// DesktopApps 是桌面应用路径（macOS .app 或 Windows 安装目录，支持 $ENV 展开）。
	DesktopApps []string

	// RuleIDs 是归属于该 agent 的清理规则 ID；agent 运行时这些规则被否决。
	RuleIDs []string
}

// Env 抽象安装检测所需的外部环境，便于测试注入。
type Env struct {
	Home     string
	Exists   func(path string) bool
	LookPath func(file string) (string, error)
}

// DefaultEnv 返回基于真实文件系统的环境。可执行文件只在固定系统目录中查找
// （executil.Lookup），不读 PATH：安装检测的结果会驱动后续的删除闸门，不能
// 让用户可写目录里放一个同名程序就改变「这个 agent 装没装」的判断。
func DefaultEnv() Env {
	home, _ := os.UserHomeDir()
	return Env{
		Home: home,
		Exists: func(p string) bool {
			_, err := os.Stat(p)
			return err == nil
		},
		LookPath: executil.Lookup,
	}
}

// Installed 判断 agent 是否安装：home 目录、PATH 可执行文件、桌面应用三者任一存在即视为已安装。
// 三类信号是析取关系，任何一个命中都足以说明用户装过该 agent。
func (a Agent) Installed(env Env) bool {
	for _, h := range a.Homes {
		if env.Exists(expand(h, env.Home)) {
			return true
		}
	}
	for _, b := range a.Binaries {
		if _, err := env.LookPath(b); err == nil {
			return true
		}
	}
	for _, d := range a.DesktopApps {
		if env.Exists(expand(d, env.Home)) {
			return true
		}
	}
	return false
}

// expand 展开 ~ 前缀与环境变量。home 为空时，~ 路径返回空串，使 Exists 判为不存在。
func expand(p, home string) string {
	if strings.HasPrefix(p, "~") {
		if home == "" {
			return ""
		}
		p = home + p[1:]
	}
	return os.ExpandEnv(p)
}

// Builtins 返回内置的 agent 注册表。进程名与 internal/core/rule/rules/agents.toml 中的规则 ID 对齐。
func Builtins() []Agent {
	return []Agent{
		{
			ID:          "claude",
			Name:        "Claude Code",
			Processes:   []string{"claude", "Claude"},
			Homes:       []string{"~/.claude"},
			Binaries:    []string{"claude"},
			DesktopApps: []string{"/Applications/Claude.app", "$LOCALAPPDATA/Programs/Claude"},
			RuleIDs:     []string{"agent-claude-logs"},
		},
		{
			ID:        "codex",
			Name:      "Codex",
			Processes: []string{"codex"},
			Homes:     []string{"~/.codex"},
			Binaries:  []string{"codex"},
			RuleIDs:   []string{"agent-codex-cache"},
		},
		{
			ID:          "ollama",
			Name:        "Ollama",
			Processes:   []string{"ollama", "Ollama"},
			Homes:       []string{"~/.ollama"},
			Binaries:    []string{"ollama"},
			DesktopApps: []string{"/Applications/Ollama.app", "$LOCALAPPDATA/Programs/Ollama"},
			RuleIDs:     []string{"ollama-models"},
		},
		{
			ID:          "cursor",
			Name:        "Cursor",
			Processes:   []string{"Cursor"},
			Homes:       []string{"~/.cursor"},
			Binaries:    []string{"cursor"},
			DesktopApps: []string{"/Applications/Cursor.app", "$LOCALAPPDATA/Programs/cursor"},
			RuleIDs:     []string{"cursor-cache-darwin"},
		},
		// Social / download tools. Veto reuses the same process detector so a
		// running app never has its cache moved out from under it.
		{
			ID:          "wechat",
			Name:        "微信",
			Processes:   []string{"WeChat", "WeChatAppEx", "wechat"},
			DesktopApps: []string{"/Applications/WeChat.app"},
			RuleIDs:     []string{"wechat-cache"},
		},
		{
			ID:          "qq",
			Name:        "QQ",
			Processes:   []string{"QQ", "QQHelper"},
			DesktopApps: []string{"/Applications/QQ.app"},
			RuleIDs:     []string{"qq-cache"},
		},
		{
			ID:          "dingtalk",
			Name:        "钉钉",
			Processes:   []string{"DingTalk", "DingTalkMac"},
			DesktopApps: []string{"/Applications/DingTalk.app"},
			RuleIDs:     []string{"dingtalk-cache"},
		},
		{
			ID:          "lark",
			Name:        "飞书",
			Processes:   []string{"Lark", "Feishu"},
			DesktopApps: []string{"/Applications/Lark.app"},
			RuleIDs:     []string{"lark-cache"},
		},
		{
			ID:          "telegram",
			Name:        "Telegram",
			Processes:   []string{"Telegram"},
			DesktopApps: []string{"/Applications/Telegram.app"},
			RuleIDs:     []string{"telegram-cache"},
		},
	}
}
