package cli

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	coreengine "github.com/HanoCode/CachePal/internal/core/engine"
	"github.com/HanoCode/CachePal/internal/mcp"
)

// cmdMCP 分发 MCP 相关子命令。
//
//	CachePal mcp          在 stdio 上跑 MCP server（供 Claude Code / Codex 等调用）
//	CachePal mcp config   打印客户端配置片段，不写任何文件
func cmdMCP(args []string) int {
	if len(args) > 0 && args[0] == "config" {
		return cmdMCPConfig(args[1:])
	}
	if len(args) > 0 {
		fmt.Fprintf(os.Stderr, "cachepal mcp: 未知子命令 %q（支持 config，或直接运行以启动 server）\n", args[0])
		return 3
	}

	e, err := coreengine.New("")
	if err != nil {
		fmt.Fprintf(os.Stderr, "cachepal mcp: %v\n", err)
		return 4
	}
	mcp.ServerVersion = Version

	// stdout 是协议通道，只能写 JSON-RPC；所有诊断必须走 stderr。
	fmt.Fprintf(os.Stderr, "cachepal mcp: ready (stdio, %d rules)\n", len(e.Reg.Rules))
	if err := mcp.New(os.Stdin, os.Stdout, e).Serve(); err != nil {
		fmt.Fprintf(os.Stderr, "cachepal mcp: %v\n", err)
		return 1
	}
	return 0
}

// cmdMCPConfig 输出各客户端的接入配置。刻意只打印、不落盘：
// 用户的配置文件里可能还有别的 server，自动改写风险高于收益。
func cmdMCPConfig(args []string) int {
	fs := flag.NewFlagSet("mcp config", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	client := fs.String("client", "", "输出指定客户端配置：claude | codex | cursor | all（默认 all）")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	exe, err := os.Executable()
	if err != nil || exe == "" {
		exe = "cachepal"
	}
	if resolved, rerr := filepath.Abs(exe); rerr == nil {
		exe = resolved
	}

	// 配置片段与 GUI「AI 接入」面板共用同一份生成逻辑：已授权时带上会话
	// nonce，未授权时删除工具保持禁用。
	status := mcp.GrantStatus()
	jsonBody := mcp.ClientConfig("claude", exe, status.Nonce)
	codexBody := mcp.ClientConfig("codex", exe, status.Nonce)

	which := *client
	if which == "" {
		which = "all"
	}
	switch which {
	case "claude", "cursor":
		fmt.Printf("# %s: 加入 MCP 配置（claude mcp add-json cachepal '<json>'）\n%s\n", which, jsonBody)
	case "codex":
		fmt.Printf("# codex: 追加到 ~/.codex/config.toml\n%s", codexBody)
	case "all":
		fmt.Printf("# Claude Code / Cursor (JSON)\n%s\n\n# Codex (~/.codex/config.toml)\n%s", jsonBody, codexBody)
	default:
		fmt.Fprintf(os.Stderr, "cachepal mcp config: 未知客户端 %q（claude | codex | cursor | all）\n", which)
		return 2
	}
	return 0
}
