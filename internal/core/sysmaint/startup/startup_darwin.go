//go:build darwin

package startup

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/HanoCode/CachePal/internal/core/executil"
)

// systemProgramPrefixes 是视为系统程序的程序路径前缀：这些启动项只读。
var systemProgramPrefixes = []string{"/System/", "/usr/sbin/", "/usr/libexec/", "/bin/", "/sbin/"}

// macScanner 枚举 LaunchAgents 并合并 launchctl 状态（字段对齐 dsh StartupService）。
type macScanner struct{}

// Scan 返回用户级 + 系统级 LaunchAgents 清单。launchctl 查询失败时对应项
// Unknown=true（fail-closed：锁定操作而不是放行盲操作）。
func Scan() ([]Item, error) {
	home, _ := os.UserHomeDir()
	if home == "" {
		return nil, ErrUnsupported
	}
	dirs := []struct {
		dir    string
		source Source
	}{
		{filepath.Join(home, "Library", "LaunchAgents"), SourceUser},
		{"/Library/LaunchAgents", SourceSystem},
	}
	loaded := loadedLabels()
	disabled := disabledLabels()
	// launchctl 任一查询失败 → 全部标 Unknown（状态不可得，操作全部锁定）。
	stateOK := loaded != nil && disabled != nil

	var items []Item
	for _, d := range dirs {
		entries, err := os.ReadDir(d.dir)
		if err != nil {
			continue // 目录不存在（多数用户没有系统级目录）不算错误
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".plist") {
				continue
			}
			path := filepath.Join(d.dir, e.Name())
			item := parsePlist(path, d.source)
			if stateOK {
				item.Loaded = loaded[item.Label]
				item.Disabled = disabled[item.Label]
			} else {
				item.Unknown = true
			}
			lockIfSystem(&item)
			items = append(items, item)
		}
	}
	return items, nil
}

// parsePlist 解析 LaunchAgents plist 的 Label / RunAtLoad / Program。
// Go 标准库没有 plist 解析器；plist 是 XML，用简单文本提取（Label/RunAtLoad/
// Program/ProgramArguments 键都是顶层简单结构，dsh 同样只读这几个键）。
// 解析失败时 Label 退化为文件名去扩展名，保持条目可见。
func parsePlist(path string, source Source) Item {
	item := Item{
		Path:      path,
		Source:    source,
		Label:     strings.TrimSuffix(filepath.Base(path), ".plist"),
		RunAtLoad: false,
		Kind:      "后台服务",
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return item
	}
	xml := string(data)
	item.Label = xmlValue(xml, "Label")
	if item.Label == "" {
		item.Label = strings.TrimSuffix(filepath.Base(path), ".plist")
	}
	// RunAtLoad 在 plist 里是 <true/> 布尔标签（不是 <string>）。
	if i := strings.Index(xml, "<key>RunAtLoad</key>"); i >= 0 {
		rest := xml[i+len("<key>RunAtLoad</key>"):]
		if strings.HasPrefix(strings.TrimSpace(rest), "<true/>") {
			item.RunAtLoad = true
		}
	}
	if p := xmlValue(xml, "Program"); p != "" {
		item.Program = p
	} else {
		// ProgramArguments 数组取第一个 <string>；提取不到就留空。
		item.Program = firstArrayString(xml, "ProgramArguments")
	}
	if args := arrayStrings(xml, "ProgramArguments"); len(args) > 1 {
		item.Arguments = strings.Join(args[1:], " ")
	}
	if strings.HasSuffix(item.Program, ".app/Contents/MacOS/"+filepath.Base(item.Program)) {
		item.Kind = "登录项"
	}
	item.IconDataURL = programIcon(item.Program)
	return item
}

func arrayStrings(xml, key string) []string {
	marker := "<key>" + key + "</key>"
	i := strings.Index(xml, marker)
	if i < 0 {
		return nil
	}
	rest := xml[i+len(marker):]
	a, b := strings.Index(rest, "<array>"), strings.Index(rest, "</array>")
	if a < 0 || b < a {
		return nil
	}
	body := rest[a+len("<array>") : b]
	var out []string
	for {
		s := strings.Index(body, "<string>")
		if s < 0 {
			break
		}
		body = body[s+len("<string>"):]
		e := strings.Index(body, "</string>")
		if e < 0 {
			break
		}
		out = append(out, strings.TrimSpace(body[:e]))
		body = body[e+len("</string>"):]
	}
	return out
}

// programIcon 只生成小图标 data URL，避免把应用资源原样传给前端。
func programIcon(program string) string {
	app := program
	if i := strings.Index(app, ".app/"); i >= 0 {
		app = app[:i+4]
	}
	if !strings.HasSuffix(app, ".app") {
		return ""
	}
	resources := filepath.Join(app, "Contents", "Resources")
	entries, err := os.ReadDir(resources)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".icns") {
			continue
		}
		tmp, err := os.CreateTemp("", "cachepal-startup-icon-*.png")
		if err != nil {
			continue
		}
		path := tmp.Name()
		_ = tmp.Close()
		_, err = executil.Run(context.Background(), 15*time.Second, "sips", "-s", "format", "png", "--resampleHeightWidth", "64", "64", filepath.Join(resources, e.Name()), "--out", path)
		data, readErr := os.ReadFile(path)
		_ = os.Remove(path)
		if err == nil && readErr == nil && len(data) > 0 && len(data) <= 128*1024 {
			return "data:image/png;base64," + base64.StdEncoding.EncodeToString(data)
		}
	}
	return ""
}

// xmlValue 提取 <key>K</key> 后第一个 <string> 值（plist XML 简单提取）。
func xmlValue(xml, key string) string {
	marker := "<key>" + key + "</key>"
	i := strings.Index(xml, marker)
	if i < 0 {
		return ""
	}
	rest := xml[i+len(marker):]
	s := strings.Index(rest, "<string>")
	if s < 0 {
		return ""
	}
	rest = rest[s+len("<string>"):]
	e := strings.Index(rest, "</string>")
	if e < 0 {
		return ""
	}
	return strings.TrimSpace(rest[:e])
}

// firstArrayString 提取 <key>K</key> 后 <array> 内的第一个 <string>。
func firstArrayString(xml, key string) string {
	marker := "<key>" + key + "</key>"
	i := strings.Index(xml, marker)
	if i < 0 {
		return ""
	}
	rest := xml[i+len(marker):]
	a := strings.Index(rest, "<array>")
	if a < 0 {
		return ""
	}
	arr := rest[a+len("<array>"):]
	s := strings.Index(arr, "<string>")
	if s < 0 {
		return ""
	}
	arr = arr[s+len("<string>"):]
	e := strings.Index(arr, "</string>")
	if e < 0 {
		return ""
	}
	return strings.TrimSpace(arr[:e])
}

// loadedLabels 返回 launchctl list 里已加载的 label 集合；失败返回 nil。
func loadedLabels() map[string]bool {
	out, err := runLaunchctl("list")
	if err != nil {
		return nil
	}
	set := make(map[string]bool)
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		// 行格式：PID Status Label
		if len(fields) >= 3 {
			set[fields[2]] = true
		}
	}
	return set
}

// disabledLabels 返回 launchd disabled db 中被禁用的 label 集合；失败返回 nil。
func disabledLabels() map[string]bool {
	uid := os.Getuid()
	out, err := runLaunchctl("print-disabled", fmt.Sprintf("gui/%d", uid))
	if err != nil {
		return nil
	}
	set := make(map[string]bool)
	for _, line := range strings.Split(string(out), "\n") {
		// 行格式：\"com.example.agent\" => disabled
		if strings.Contains(line, "=> disabled") {
			if label, ok := strings.CutPrefix(strings.TrimSpace(line), `"`); ok {
				if l, _, ok2 := strings.Cut(label, `"`); ok2 {
					set[l] = true
				}
			}
		}
	}
	return set
}

// lockIfSystem 按 com.apple.* 前缀与系统路径程序锁定条目（只读展示）。
func lockIfSystem(item *Item) {
	if item.Source != SourceUser {
		item.CanToggle = false
		return
	}
	prog := item.Program
	if item.Label != "" && strings.HasPrefix(item.Label, "com.apple.") {
		item.AppleSystem = true
	}
	if prog != "" {
		for _, p := range systemProgramPrefixes {
			if strings.HasPrefix(prog, p) {
				item.AppleSystem = true
				break
			}
		}
	}
	item.CanToggle = !item.AppleSystem && !item.Unknown
}

// Disable 持久化禁用一个用户级启动项：bootout（停止当前加载）+ disable（写入
// disabled db，重启后保持）。bootout 失败不阻断（可能本来没加载）。
// service-target 用单参数 gui/<uid>/<label> 形式（launchctl help disable 确认）。
func Disable(item Item) ToggleResult {
	if !item.CanToggle {
		return ToggleResult{Outcome: ToggleDenied, Message: "系统级启动项需要管理员权限，仅支持查看"}
	}
	target := fmt.Sprintf("gui/%d/%s", os.Getuid(), item.Label)
	_, _ = runLaunchctl("bootout", target)
	if out, err := runLaunchctl("disable", target); err != nil {
		return ToggleResult{Outcome: ToggleFailed, Message: strings.TrimSpace(string(out))}
	}
	return ToggleResult{Outcome: ToggleOK, Message: fmt.Sprintf("已禁用 %s", item.Label)}
}

// Enable 清除 disabled 标记并立即加载（bootstrap；already bootstrapped 视为成功）。
func Enable(item Item) ToggleResult {
	if !item.CanToggle {
		return ToggleResult{Outcome: ToggleDenied, Message: "系统级启动项需要管理员权限，仅支持查看"}
	}
	uid := os.Getuid()
	if out, err := runLaunchctl("enable", fmt.Sprintf("gui/%d/%s", uid, item.Label)); err != nil {
		return ToggleResult{Outcome: ToggleFailed, Message: strings.TrimSpace(string(out))}
	}
	// bootstrap 失败但输出含 already 视为成功（dsh 同款豁免）。
	if out, err := runLaunchctl("bootstrap", fmt.Sprintf("gui/%d", uid), item.Path); err != nil {
		msg := strings.TrimSpace(string(out))
		if !strings.Contains(msg, "already") {
			return ToggleResult{Outcome: ToggleFailed, Message: msg}
		}
	}
	return ToggleResult{Outcome: ToggleOK, Message: fmt.Sprintf("已启用 %s", item.Label)}
}

// runLaunchctl 通过固定系统目录调用 launchctl（/bin/launchctl），不读 PATH。
func runLaunchctl(args ...string) ([]byte, error) {
	return executil.Run(context.Background(), 15*time.Second, "launchctl", args...)
}
