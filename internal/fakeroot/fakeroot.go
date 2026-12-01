// Package fakeroot 提供固定的假根目录夹具：一个与真实用户目录结构一致的
// 临时树（.claude/.codex/.ollama/Library 等），测试把 home 指向它，
// 全程不触碰真实数据。
//
// 结构对齐 SenseScrub 的 internal/testdata/fakeroot，并与
// internal/core/rule/rules 中的内置规则路径一一对应，
// 使 LoadBuiltin + Scan 能在假根上端到端运行。
package fakeroot

import (
	"os"
	"path/filepath"
	"testing"
)

// File 描述夹具中的一个文件：相对假根的路径与内容。
type File struct {
	Path    string
	Content string
}

// fixture 是固定的目录与文件清单。新增规则时在此补充对应路径。
var fixture = []File{
	// Claude Code：会话目录（受保护）+ 可清理日志
	{Path: ".claude/projects/oldproj/session.jsonl", Content: `{"type":"session"}`},
	{Path: ".claude/logs/main.log", Content: "log line\n"},
	// Codex：会话与配置（受保护）+ 可清理缓存
	{Path: ".codex/sessions/2026-11-30.jsonl", Content: `{"type":"session"}`},
	{Path: ".codex/config.toml", Content: "model = \"x\"\n"},
	{Path: ".codex/cache/tmpfile", Content: "cache\n"},
	// Ollama：密钥（受保护）+ 模型权重（measure_only）
	{Path: ".ollama/id_ed25519", Content: "-----BEGIN OPENSSH PRIVATE KEY-----\n"},
	{Path: ".ollama/models/weights.bin", Content: "weights"},
	// Linux 用户级 Flatpak 运行时（sys-flatpak-unused，no_path_delete）
	{Path: "local/share/flatpak/runtime/runtime.bin", Content: "flatpak-runtime"},
	// macOS 通用缓存根
	{Path: "Library/Caches/SomeApp/blob.bin", Content: "appcache"},
	// 凭证类文件：任何规则都不得触碰
	{Path: "Library/Caches/App/.env", Content: "SECRET=1"},
}

// New 在 t.TempDir() 下构建假根并填充夹具，返回假根路径。
// 子测试共享同一假根时应在父测试中调用一次。
func New(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, f := range fixture {
		abs := filepath.Join(root, filepath.FromSlash(f.Path))
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", f.Path, err)
		}
		if err := os.WriteFile(abs, []byte(f.Content), 0o644); err != nil {
			t.Fatalf("write %s: %v", f.Path, err)
		}
	}
	return root
}
