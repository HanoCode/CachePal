// Package aiagent 维护「AI 工具」页的 agent 注册表与扫描逻辑。
//
// 设计要点（对齐 DESIGN.md 与技能页的裁剪定位）：
//   - 只做清单与证据：识别已安装的 AI agent，列出各 agent 磁盘上可清理的
//     目标（缓存 / 日志 / 会话 / 备份），量出大小并标注风险级别；
//     不做安装、升级、配置修改。
//   - 风险级别直接复用 rule.Risk 的 7 级语义，是唯一权威；前端只做颜色映射，
//     勾选语义（Selectable / DefaultSelected）由 services 层按同一模型执行。
//   - 目录不存在是常态：未安装的 agent 仍出现在清单里（installed=false），
//     条目缺失时静默跳过。
//   - 本包只产数据，不执行删除；删除由 services 层复用 policy → clean → trash
//     → undo 流水线。
package aiagent

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Target 是一个 agent 磁盘上的一类可清理目标。
type Target struct {
	// ID 稳定标识（agentKey/targetID），用于日志与候选 RuleID。
	ID string
	// Name 展示名（如「会话记录」）。
	Name string
	// Desc 一句话说明后果（如「本地 AI 会话，删后无法在 CLI 里回看」）。
	Desc string
	// Risk 风险级别，取值必须是 rule.Risk 的 7 级之一（字符串形式）。
	Risk string
	// Path 目标路径，支持 ~ 前缀；可以是目录或文件。
	Path string
	// Glob 非空时按 Path 目录下的 glob 模式匹配多个路径（合并为一个条目）。
	Glob string
}

// Agent 是一个 AI 工具的注册项。
type Agent struct {
	// Key 稳定标识。
	Key string
	// Name 展示名（如 Claude Code）。
	Name string
	// Desc 一句话定位。
	Desc string
	// DetectPaths 任一存在即视为已安装（支持 ~ 前缀）。
	DetectPaths []string
	// HomePath 主目录，详情页展示（取 DetectPaths 第一个，展示用 ~ 缩写）。
	HomePath string
	// Targets 可清理目标。
	Targets []Target
	// Icon 图标组件路径或名称，用于在 UI 中展示 agent logo。
	Icon string
}

// Item 是一次扫描出的单个可清理条目。
type Item struct {
	// AgentKey 所属 agent。
	AgentKey string `json:"agentKey"`
	// TargetID 目标 ID。
	TargetID string `json:"targetID"`
	// Name 展示名。
	Name string `json:"name"`
	// Desc 后果说明。
	Desc string `json:"desc"`
	// Risk 风险级别（rule.Risk 字符串）。
	Risk string `json:"risk"`
	// Path 主路径（展示用）。
	Path string `json:"path"`
	// Paths 实际命中的全部路径（glob 时可能多于一条）。
	Paths []string `json:"paths"`
	// SizeBytes 聚合大小（后端算好下发，前端不 stat）。
	SizeBytes int64 `json:"sizeBytes"`
	// FileCount 文件数。
	FileCount int `json:"fileCount"`
}

// AgentScan 是一个 agent 的扫描结果。
type AgentScan struct {
	// Key agent 标识。
	Key string `json:"key"`
	// Name 展示名。
	Name string `json:"name"`
	// Desc 一句话定位。
	Desc string `json:"desc"`
	// Icon 图标标识，用于前端渲染 agent logo。
	Icon string `json:"icon"`
	// Installed 是否检测到（任一 DetectPaths 存在）。
	Installed bool `json:"installed"`
	// HomePath 主目录（~ 缩写展示）。
	HomePath string `json:"homePath"`
	// Items 可清理条目（已按大小降序）。未安装或无可清理项时为空。
	Items []Item `json:"items"`
	// TotalBytes 全部条目聚合大小。
	TotalBytes int64 `json:"totalBytes"`
	// ScannedAt 扫描时间。
	ScannedAt time.Time `json:"scannedAt"`
}

// Registry 返回内置 agent 注册表。每次调用返回新切片，调用方可自由改写。
// 目录变体（如 Trae / Trae CN）在这里展开为独立的 agent 项。
func Registry() []Agent {
	agents := []Agent{
		{
			Key:      "claude",
			Name:     "Claude Code",
			Desc:     "Anthropic 官方 CLI agent",
			Icon:     "Bot",
			HomePath: "~/.claude",
			DetectPaths: []string{"~/.claude"},
			Targets: []Target{
				{ID: "projects", Name: "会话记录", Desc: "各项目的本地会话与转录，删后 CLI 里无法再回看", Risk: "sensitive", Path: "~/.claude/projects"},
				{ID: "shell-snapshots", Name: "终端快照", Desc: "会话用的 shell 环境快照，按需重新生成", Risk: "safe", Path: "~/.claude/shell-snapshots"},
				{ID: "cache", Name: "缓存", Desc: "界面加载用的缓存，需要时会重新生成", Risk: "safe", Path: "~/.claude/cache"},
				{ID: "downloads", Name: "下载文件", Desc: "会话中下载的文件，删后需重新下载", Risk: "confirm", Path: "~/.claude/downloads"},
				{ID: "telemetry", Name: "遥测数据", Desc: "本地缓存的遥测事件，未上报前删除只影响统计", Risk: "safe", Path: "~/.claude/telemetry"},
				{ID: "backups", Name: "配置备份", Desc: "配置文件的自动备份，删后不可回滚", Risk: "regret", Path: "~/.claude/backups"},
			},
		},
		{
			Key:      "codex",
			Name:     "Codex CLI",
			Desc:     "OpenAI Codex 命令行 agent",
			Icon:     "Code",
			HomePath: "~/.codex",
			DetectPaths: []string{"~/.codex"},
			Targets: []Target{
				{ID: "sessions", Name: "会话记录", Desc: "本地会话转录，删后无法再回看历史", Risk: "sensitive", Path: "~/.codex/sessions"},
				{ID: "computer-use", Name: "屏幕操作记录", Desc: "computer-use 抓取的屏幕截图，含屏幕内容", Risk: "sensitive", Path: "~/.codex/computer-use"},
				{ID: "shell-snapshots", Name: "终端快照", Desc: "会话用的 shell 环境快照，按需重新生成", Risk: "safe", Path: "~/.codex/shell_snapshots"},
				{ID: "logs", Name: "日志数据库", Desc: "运行日志（含 wal/shm），调试时可能需要", Risk: "confirm", Path: "~/.codex", Glob: "logs_*.sqlite*"},
				{ID: "tmp", Name: "临时文件", Desc: "运行期临时目录，随时可清", Risk: "safe", Path: "~/.codex/tmp"},
				{ID: "visualizations", Name: "可视化缓存", Desc: "渲染缓存，需要时会重新生成", Risk: "safe", Path: "~/.codex/visualizations"},
			},
		},
		{
			Key:      "gemini",
			Name:     "Gemini CLI",
			Desc:     "Google Gemini 命令行 agent",
			Icon:     "Gem",
			HomePath: "~/.gemini",
			DetectPaths: []string{"~/.gemini"},
			Targets: []Target{
				{ID: "tmp", Name: "会话临时目录", Desc: "本地会话数据，删后无法再回看", Risk: "sensitive", Path: "~/.gemini/tmp"},
			},
		},
	}

	// Trae 是 VSCode 系 IDE，目录按发行变体分开；每个已知的变体注册为独立 agent，
	// 目录不存在时 installed=false，前端自然不展示。
	traeVariants := []string{"Trae", "Trae CN"}
	for _, v := range traeVariants {
		base := "~/Library/Application Support/" + v
		agents = append(agents, Agent{
			Key:         "trae-" + strings.ToLower(strings.ReplaceAll(v, " ", "-")),
			Name:        "TRAE (" + v + ")",
			Desc:        "TRAE IDE 本地数据",
			Icon:        "Code",
			HomePath:    base,
			DetectPaths: []string{base},
			Targets:     traeTargets(base),
		})
	}
	return agents
}

// traeTargets 生成一个 Trae 变体的可清理目标（VSCode 系目录布局）。
func traeTargets(base string) []Target {
	return []Target{
		{ID: "cached-data", Name: "IDE 编译缓存", Desc: "各版本留下的代码缓存，旧版本的已经用不上，会重新生成", Risk: "safe", Path: base + "/CachedData"},
		{ID: "cache", Name: "内置网页缓存", Desc: "内置页面的网页缓存，需要时会重新下载", Risk: "safe", Path: base + "/Cache"},
		{ID: "code-cache", Name: "内置网页代码缓存", Desc: "内置页面的脚本编译缓存，需要时会重新生成", Risk: "safe", Path: base + "/Code Cache"},
		{ID: "gpu-cache", Name: "GPU 缓存", Desc: "渲染缓存，需要时会重新生成", Risk: "safe", Path: base + "/GPUCache"},
		{ID: "dawn-cache", Name: "图形缓存", Desc: "WebGPU 图形缓存，需要时会重新生成", Risk: "safe", Path: base + "/DawnGraphiteCache"},
		{ID: "dawn-webgpu-cache", Name: "WebGPU 缓存", Desc: "WebGPU 着色缓存，需要时会重新生成", Risk: "safe", Path: base + "/DawnWebGPUCache"},
		{ID: "logs", Name: "IDE 日志", Desc: "每次启动写下的诊断记录，正在用的那份会保留", Risk: "confirm", Path: base + "/logs"},
		{ID: "crashpad", Name: "崩溃转储", Desc: "崩溃报告，仅用于排查问题", Risk: "safe", Path: base + "/Crashpad"},
		{ID: "service-worker", Name: "离线数据", Desc: "内置页面为离线打开存下的数据，会重新缓存", Risk: "safe", Path: base + "/Service Worker"},
		{ID: "backups", Name: "代码改动快照", Desc: "Agent 改代码前存下的备份，用来撤回它的修改", Risk: "regret", Path: base + "/Backups"},
		{ID: "local-storage", Name: "界面与会话数据", Desc: "内置页面的本地存储（含对话数据），清后需重新登录", Risk: "sensitive", Path: base + "/Local Storage"},
		{ID: "web-storage", Name: "网页存储", Desc: "内置页面的网页数据（含对话数据），清后需重新登录", Risk: "sensitive", Path: base + "/WebStorage"},
	}
}

// Scan 扫描一个 agent：检测安装状态，逐目标测量大小。
// 目录不存在是常态，静默跳过；读取失败逐项容错，不中断整体。
func Scan(home string, a Agent) AgentScan {
	out := AgentScan{
		Key:       a.Key,
		Name:      a.Name,
		Desc:      a.Desc,
		Icon:      a.Icon,
		HomePath:  a.HomePath,
		ScannedAt: time.Now(),
	}

	installed := false
	for _, p := range a.DetectPaths {
		if st, err := os.Stat(expandHome(p, home)); err == nil && st.IsDir() {
			installed = true
			break
		}
	}
	out.Installed = installed
	if !installed {
		out.Items = []Item{}
		return out
	}

	for _, t := range a.Targets {
		paths := resolveTarget(home, t)
		if len(paths) == 0 {
			continue
		}
		var size int64
		var files int
		for _, p := range paths {
			s, c := measure(p)
			size += s
			files += c
		}
		if size == 0 && files == 0 {
			continue // 空目标不上清单
		}
		out.Items = append(out.Items, Item{
			AgentKey:  a.Key,
			TargetID:  t.ID,
			Name:      t.Name,
			Desc:      t.Desc,
			Risk:      t.Risk,
			Path:      paths[0],
			Paths:     paths,
			SizeBytes: size,
			FileCount: files,
		})
		out.TotalBytes += size
	}

	// 大的排前面（数字优先，最大可回收项一眼可见）。
	sort.SliceStable(out.Items, func(i, j int) bool {
		return out.Items[i].SizeBytes > out.Items[j].SizeBytes
	})
	if out.Items == nil {
		out.Items = []Item{}
	}
	return out
}

// ScanAll 扫描注册表里的全部 agent。
func ScanAll(home string, agents []Agent) []AgentScan {
	out := make([]AgentScan, 0, len(agents))
	for _, a := range agents {
		out = append(out, Scan(home, a))
	}
	return out
}

// resolveTarget 解析一个目标的命中路径：无 glob 时返回存在的 Path 本身；
// 有 glob 时返回 Path 目录下匹配的条目（按名排序，结果稳定）。
func resolveTarget(home string, t Target) []string {
	root := expandHome(t.Path, home)
	if root == "" {
		return nil
	}
	if t.Glob == "" {
		if _, err := os.Stat(root); err != nil {
			return nil
		}
		return []string{root}
	}
	matches, err := filepath.Glob(filepath.Join(root, t.Glob))
	if err != nil {
		return nil
	}
	sort.Strings(matches)
	return matches
}

// measure 统计一个路径的大小与文件数。目录则递归（内部软链不跟随不统计），
// 文件直接取大小。
func measure(root string) (int64, int) {
	st, err := os.Lstat(root)
	if err != nil {
		return 0, 0
	}
	if !st.IsDir() {
		if st.Mode()&os.ModeSymlink != 0 {
			return 0, 0
		}
		return st.Size(), 1
	}
	var size int64
	var files int
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil // 逐项容错
		}
		if d.Type()&os.ModeSymlink != 0 {
			return filepath.SkipDir // 内部软链不跟随不统计
		}
		if d.IsDir() {
			return nil
		}
		files++
		if info, err := d.Info(); err == nil {
			size += info.Size()
		}
		return nil
	})
	return size, files
}

// expandHome 展开 ~ 前缀。home 为空且路径以 ~ 开头时返回空串（调用方跳过）。
func expandHome(p, home string) string {
	if !strings.HasPrefix(p, "~") {
		return p
	}
	if home == "" {
		return ""
	}
	return filepath.Join(home, p[1:])
}
