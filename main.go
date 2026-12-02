package main

import (
	"embed"
	"os"

	"github.com/HanoCode/CachePal/internal/app"
	"github.com/HanoCode/CachePal/internal/cli"
)

// Wails uses Go's `embed` package to embed the frontend files into the binary.
// Any files in the frontend/dist folder will be embedded into the binary and
// made available to the frontend.
// See https://pkg.go.dev/embed for more information.

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	// 同一个二进制既是 GUI 也是 MCP server：AI 客户端配置里直接指向它即可，
	// 不需要用户另外构建 CLI。其余参数仍交给 GUI（不解析）。
	if len(os.Args) > 1 && os.Args[1] == "mcp" {
		os.Exit(cli.Main(os.Args[1:]))
	}
	app.Run(assets)
}
