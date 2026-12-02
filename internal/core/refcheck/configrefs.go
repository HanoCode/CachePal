package refcheck

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
)

// configFiles 是可能被用户手工写入应用路径的配置位置。只读扫描，
// 不解析 JSON 结构，也不修改任何文件；证据只用于提示。
func configFiles() []string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return nil
	}
	paths := []string{
		filepath.Join(home, ".zshrc"),
		filepath.Join(home, ".zprofile"),
		filepath.Join(home, ".bashrc"),
		filepath.Join(home, ".bash_profile"),
		filepath.Join(home, ".profile"),
		filepath.Join(home, ".config", "mcp.json"),
		filepath.Join(home, ".claude", "settings.json"),
		filepath.Join(home, ".codex", "config.toml"),
		filepath.Join(home, ".workbuddy", "mcp.json"),
	}
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		if info, err := os.Stat(p); err == nil && info.Mode().IsRegular() {
			out = append(out, p)
		}
	}
	return out
}

// ConfigRefs 在 shell / hook / MCP 配置中查找对某个应用的文本引用。
// 只返回文件与行号；调用方不得据此自动修改配置。
func ConfigRefs(name, bundleID string) []Evidence {
	needles := make([]string, 0, 2)
	for _, n := range []string{name, bundleID} {
		n = strings.TrimSpace(n)
		if len(n) >= 4 {
			needles = append(needles, n)
		}
	}
	if len(needles) == 0 {
		return nil
	}
	var out []Evidence
	for _, path := range configFiles() {
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		line := 0
		count := 0
		sc := bufio.NewScanner(f)
		for sc.Scan() && count < 3 {
			line++
			text := sc.Text()
			for _, needle := range needles {
				if strings.Contains(strings.ToLower(text), strings.ToLower(needle)) {
					out = append(out, Evidence{File: path, Line: line, Kind: "consumer"})
					count++
					break
				}
			}
		}
		_ = f.Close()
		if len(out) >= 12 {
			break
		}
	}
	return out
}
