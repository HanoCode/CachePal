// Package aiagent 维护「AI 工具」页的 agent 注册表与扫描逻辑。
//
// 设计要点（对齐 DESIGN.md 与技能页的裁剪定位，检测思路参考 magpie）：
//   - 只做清单与证据：识别已安装的 AI agent，列出各 agent 磁盘上可清理的
//     目标（缓存 / 日志 / 会话 / 备份），量出大小并标注风险级别；
//     不做安装、升级、配置修改。
//   - 检测是多信号的：配置目录（含环境变量重定向）、PATH 上的可执行、
//     macOS 应用包，任一命中即视为已安装；目录判定带防误报（只装了技能
//     安装器的 skills/ 或只剩卸载残留 logs/cache 的空壳不算安装）。
//   - 风险级别直接复用 rule.Risk 的 7 级语义，是唯一权威；前端只做颜色映射，
//     勾选语义（Selectable / DefaultSelected）由 services 层按同一模型执行。
//   - 未安装的 agent 仍出现在清单里（installed=false），前端据此分区展示；
//     条目缺失时静默跳过。
//   - 本包只产数据，不执行删除；删除由 services 层复用 policy → clean → trash
//     → undo 流水线。
package aiagent

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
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

// Agent 是一个 AI 工具的注册项。检测信号（DetectEnv / DetectPaths /
// DetectBins / DetectApps）任一命中即视为已安装。
type Agent struct {
	// Key 稳定标识。
	Key string
	// Name 展示名（如 Claude Code）。
	Name string
	// Desc 一句话定位。
	Desc string
	// Icon 品牌 logo 名（前端按它取真实品牌 SVG，而非通用图标）。
	Icon string
	// Logo 网站目录图标资产 key（对应 frontend/src/assets/agents/site/<key>.*）。
	// 仅来自 aiidelist.com 的工具才有；手写条目没有对应网站条目时留空。
	Logo string
	// DetectEnv 环境变量名：其值指向 agent 的配置目录（如 CLAUDE_CONFIG_DIR）。
	// 任一变量有值且指向存在的目录即视为已安装，优先于 DetectPaths。
	DetectEnv []string
	// DetectPaths 任一目录存在且非空壳即视为已安装（支持 ~ 前缀）。
	DetectPaths []string
	// DetectBins 任一可执行在 PATH 上即视为已安装。
	DetectBins []string
	// DetectApps 任一应用包存在于 /Applications 或 ~/Applications
	// 即视为已安装（仅 darwin 生效，值为不含 .app 后缀的名字）。
	DetectApps []string
	// HomePath 主目录，详情页展示（展示用 ~ 缩写）。
	HomePath string
	// Targets 可清理目标；未知布局的 agent 可为空（只做发现不做清理）。
	Targets []Target
	// CatalogOnly 表示仅来自网站目录、无本地安装形态（纯 Web/Cloud 工具）。
	// 这类条目无检测信号，installed 恒为 false，只用于清单展示与描述对齐。
	CatalogOnly bool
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
	// Icon 品牌 logo 名，前端渲染 agent 真实 logo。
	Icon string `json:"icon"`
	// Logo 网站目录图标资产 key，前端据此取本地镜像；无对应条目时省略。
	Logo string `json:"logo,omitempty"`
	// Installed 是否检测到（任一检测信号命中）。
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
// 目录变体（Trae/Trae CN、Qoder/Qoder CN、WorkBuddy/WorkBuddy AI 等）
// 展开为独立 agent 项；目录不存在时 installed=false，前端分区展示。
func Registry() []Agent {
	agents := []Agent{
		{
			Key:         "claude",
			Name:        "Claude Code",
			Desc:        "Anthropic 官方 CLI agent",
			Icon:        "claude",
			HomePath:    "~/.claude",
			DetectEnv:   []string{"CLAUDE_CONFIG_DIR"},
			DetectPaths: []string{"~/.claude"},
			DetectBins:  []string{"claude"},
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
			Key:         "codex",
			Name:        "Codex CLI",
			Desc:        "OpenAI Codex 命令行 agent",
			Icon:        "codex",
			HomePath:    "~/.codex",
			DetectEnv:   []string{"CODEX_HOME"},
			DetectPaths: []string{"~/.codex"},
			DetectBins:  []string{"codex"},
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
			Key:         "gemini",
			Name:        "Gemini CLI",
			Desc:        "Google Gemini 命令行 agent",
			Icon:        "gemini",
			HomePath:    "~/.gemini",
			DetectEnv:   []string{"GEMINI_CLI_HOME"},
			DetectPaths: []string{"~/.gemini"},
			DetectBins:  []string{"gemini"},
			Targets: []Target{
				{ID: "tmp", Name: "会话临时目录", Desc: "本地会话数据，删后无法再回看", Risk: "sensitive", Path: "~/.gemini/tmp"},
			},
		},
		{
			Key:         "cursor",
			Name:        "Cursor CLI",
			Desc:        "Cursor 命令行 agent",
			Icon:        "cursor",
			HomePath:    "~/.cursor",
			DetectPaths: []string{"~/.cursor"},
			DetectBins:  []string{"cursor-agent"},
			Targets: []Target{
				{ID: "projects", Name: "会话记录", Desc: "各项目的本地会话与转录，删后无法再回看", Risk: "sensitive", Path: "~/.cursor/projects"},
				{ID: "agents", Name: "Agent 运行记录", Desc: "agent 任务的本地状态与转录，删后无法回看", Risk: "sensitive", Path: "~/.cursor/agents"},
				{ID: "computer-use", Name: "屏幕操作记录", Desc: "computer-use 抓取的屏幕内容，含屏幕信息", Risk: "sensitive", Path: "~/.cursor/computer-use-sidecar"},
				{ID: "ai-tracking", Name: "行为遥测", Desc: "本地记录的使用遥测，未上报前删除只影响统计", Risk: "safe", Path: "~/.cursor/ai-tracking"},
			},
		},
		{
			Key:         "cursor-ide",
			Name:        "Cursor (IDE)",
			Desc:        "Cursor 编辑器本地数据",
			Icon:        "cursor",
			HomePath:    "~/Library/Application Support/Cursor",
			DetectPaths: []string{"~/Library/Application Support/Cursor"},
			DetectApps:  []string{"Cursor"},
			Targets:     electronTargets("~/Library/Application Support/Cursor"),
		},
		{
			Key:         "vscode",
			Name:        "VS Code",
			Desc:        "VS Code（含 GitHub Copilot）本地数据",
			Icon:        "vscode",
			HomePath:    "~/Library/Application Support/Code",
			DetectPaths: []string{"~/Library/Application Support/Code"},
			DetectBins:  []string{"code"},
			DetectApps:  []string{"Visual Studio Code"},
			Targets: append(electronTargets("~/Library/Application Support/Code"),
				Target{ID: "workspace-storage", Name: "工作区状态", Desc: "各工作区的扩展与界面状态，删后需逐个重建", Risk: "regret", Path: "~/Library/Application Support/Code/User/workspaceStorage"},
				Target{ID: "local-history", Name: "本地文件历史", Desc: "文件修改前的本地快照，删后无法回溯历史版本", Risk: "regret", Path: "~/Library/Application Support/Code/User/History"},
			),
		},
		{
			Key:         "windsurf",
			Name:        "Windsurf",
			Desc:        "Windsurf IDE 本地数据",
			Icon:        "windsurf",
			HomePath:    "~/Library/Application Support/Windsurf",
			DetectPaths: []string{"~/Library/Application Support/Windsurf"},
			DetectBins:  []string{"windsurf"},
			DetectApps:  []string{"Windsurf"},
			Targets:     electronTargets("~/Library/Application Support/Windsurf"),
		},
		{
			Key:         "antigravity",
			Name:        "Antigravity",
			Desc:        "Google Antigravity IDE 本地数据",
			Icon:        "antigravity",
			HomePath:    "~/Library/Application Support/Antigravity",
			DetectPaths: []string{"~/Library/Application Support/Antigravity"},
			DetectApps:  []string{"Antigravity"},
			Targets:     electronTargets("~/Library/Application Support/Antigravity"),
		},
		{
			Key:         "qoder",
			Name:        "Qoder",
			Desc:        "Qoder（阿里）IDE 与 CLI 本地数据",
			Icon:        "qoder",
			HomePath:    "~/.qoder",
			DetectEnv:   []string{"QODER_CONFIG_DIR"},
			DetectPaths: []string{"~/.qoder"},
			DetectBins:  []string{"qodercli"},
			DetectApps:  []string{"Qoder"},
			Targets: []Target{
				{ID: "projects", Name: "会话记录", Desc: "各项目的本地会话与转录，删后无法再回看", Risk: "sensitive", Path: "~/.qoder/projects"},
				{ID: "memories", Name: "记忆库", Desc: "agent 记住的长期记忆，删后需重新积累", Risk: "sensitive", Path: "~/.qoder/memories"},
				{ID: "memory", Name: "记忆数据", Desc: "agent 运行期的记忆数据，删后需重新积累", Risk: "sensitive", Path: "~/.qoder/memory"},
				{ID: "file-history", Name: "文件改动快照", Desc: "改文件前存下的备份，用来撤回修改", Risk: "regret", Path: "~/.qoder/file-history"},
				{ID: "shell-snapshots", Name: "终端快照", Desc: "会话用的 shell 环境快照，按需重新生成", Risk: "safe", Path: "~/.qoder/shell-snapshots"},
				{ID: "logs", Name: "日志", Desc: "运行日志，仅用于排查问题", Risk: "confirm", Path: "~/.qoder/logs"},
				{ID: "tmp", Name: "临时文件", Desc: "运行期临时目录，随时可清", Risk: "safe", Path: "~/.qoder/tmp"},
			},
		},
		{
			Key:         "qoder-cn",
			Name:        "Qoder (CN)",
			Desc:        "Qoder 中国版本地数据",
			Icon:        "qoder",
			HomePath:    "~/.qoder-cn",
			DetectEnv:   []string{"QODERCN_CONFIG_DIR"},
			DetectPaths: []string{"~/.qoder-cn"},
			DetectBins:  []string{"qoderclicn"},
			Targets: []Target{
				{ID: "projects", Name: "会话记录", Desc: "各项目的本地会话与转录，删后无法再回看", Risk: "sensitive", Path: "~/.qoder-cn/projects"},
				{ID: "memories", Name: "记忆库", Desc: "agent 记住的长期记忆，删后需重新积累", Risk: "sensitive", Path: "~/.qoder-cn/memories"},
				{ID: "file-history", Name: "文件改动快照", Desc: "改文件前存下的备份，用来撤回修改", Risk: "regret", Path: "~/.qoder-cn/file-history"},
				{ID: "shell-snapshots", Name: "终端快照", Desc: "会话用的 shell 环境快照，按需重新生成", Risk: "safe", Path: "~/.qoder-cn/shell-snapshots"},
				{ID: "logs", Name: "日志", Desc: "运行日志，仅用于排查问题", Risk: "confirm", Path: "~/.qoder-cn/logs"},
				{ID: "tmp", Name: "临时文件", Desc: "运行期临时目录，随时可清", Risk: "safe", Path: "~/.qoder-cn/tmp"},
			},
		},
		{
			Key:         "workbuddy",
			Name:        "WorkBuddy",
			Desc:        "腾讯 WorkBuddy 桌面端本地数据",
			Icon:        "workbuddy",
			HomePath:    "~/.workbuddy",
			DetectEnv:   []string{"WORKBUDDY_CONFIG_DIR"},
			DetectPaths: []string{"~/.workbuddy"},
			DetectApps:  []string{"WorkBuddy"},
			Targets: []Target{
				{ID: "sessions", Name: "会话记录", Desc: "本地会话数据，删后无法再回看历史", Risk: "sensitive", Path: "~/.workbuddy/sessions"},
				{ID: "file-history", Name: "文件改动快照", Desc: "改文件前存下的备份，用来撤回修改", Risk: "regret", Path: "~/.workbuddy/file-history"},
				{ID: "clipboard-images", Name: "剪贴板图片", Desc: "会话中粘贴的图片缓存，删后需重新粘贴", Risk: "confirm", Path: "~/.workbuddy/clipboard-images"},
				{ID: "logs", Name: "日志", Desc: "运行日志，仅用于排查问题", Risk: "confirm", Path: "~/.workbuddy/logs"},
				{ID: "cache", Name: "缓存", Desc: "界面加载用的缓存，需要时会重新生成", Risk: "safe", Path: "~/.workbuddy/cache"},
				{ID: "editor-sdk-cache", Name: "编辑器缓存", Desc: "编辑器静态资源缓存，需要时会重新生成", Risk: "safe", Path: "~/.workbuddy/editor-sdk-static-cache"},
				{ID: "diagnostics", Name: "诊断数据", Desc: "诊断报告，仅用于排查问题", Risk: "safe", Path: "~/.workbuddy/diagnostics"},
				{ID: "shell-snapshots", Name: "终端快照", Desc: "会话用的 shell 环境快照，按需重新生成", Risk: "safe", Path: "~/.workbuddy/shell-snapshots"},
			},
		},
		{
			Key:         "workbuddy-ai",
			Name:        "WorkBuddy AI",
			Desc:        "WorkBuddy 国际版本地数据",
			Icon:        "workbuddy",
			HomePath:    "~/.workbuddy-ai",
			DetectPaths: []string{"~/.workbuddy-ai"},
			Targets: []Target{
				{ID: "sessions", Name: "会话记录", Desc: "本地会话数据，删后无法再回看历史", Risk: "sensitive", Path: "~/.workbuddy-ai/sessions"},
				{ID: "file-history", Name: "文件改动快照", Desc: "改文件前存下的备份，用来撤回修改", Risk: "regret", Path: "~/.workbuddy-ai/file-history"},
				{ID: "logs", Name: "日志", Desc: "运行日志，仅用于排查问题", Risk: "confirm", Path: "~/.workbuddy-ai/logs"},
				{ID: "cache", Name: "缓存", Desc: "界面加载用的缓存，需要时会重新生成", Risk: "safe", Path: "~/.workbuddy-ai/cache"},
			},
		},
		{
			Key:         "codebuddy",
			Name:        "CodeBuddy Code",
			Desc:        "腾讯 CodeBuddy CLI 本地数据",
			Icon:        "codebuddy",
			HomePath:    "~/.codebuddy",
			DetectEnv:   []string{"CODEBUDDY_CONFIG_DIR"},
			DetectPaths: []string{"~/.codebuddy"},
			DetectBins:  []string{"codebuddy"},
			Targets: []Target{
				{ID: "logs", Name: "日志", Desc: "运行日志，仅用于排查问题", Risk: "confirm", Path: "~/.codebuddy/logs"},
				{ID: "diagnostics", Name: "诊断数据", Desc: "诊断报告，仅用于排查问题", Risk: "safe", Path: "~/.codebuddy/diagnostics"},
			},
		},
		{
			Key:         "codebuddy-ide",
			Name:        "CodeBuddy (IDE)",
			Desc:        "CodeBuddy 桌面 IDE 本地数据",
			Icon:        "codebuddy",
			HomePath:    "~/Library/Application Support/CodeBuddyExtension",
			DetectPaths: []string{"~/Library/Application Support/CodeBuddyExtension"},
			Targets:     electronTargets("~/Library/Application Support/CodeBuddyExtension"),
		},
		{
			Key:         "zcode",
			Name:        "ZCode",
			Desc:        "智谱 ZCode CLI 本地数据",
			Icon:        "zcode",
			HomePath:    "~/.zcode",
			DetectPaths: []string{"~/.zcode"},
			DetectBins:  []string{"zcode"},
			Targets: []Target{
				{ID: "computer-use", Name: "屏幕操作记录", Desc: "computer-use 抓取的屏幕内容，含屏幕信息", Risk: "sensitive", Path: "~/.zcode/computer-use"},
				{ID: "backup", Name: "备份", Desc: "运行期留存的备份，删后不可回滚", Risk: "regret", Path: "~/.zcode/backup"},
				{ID: "tmp", Name: "临时文件", Desc: "运行期临时目录，随时可清", Risk: "safe", Path: "~/.zcode/tmp"},
			},
		},
		{
			Key:         "jcode",
			Name:        "jcode",
			Desc:        "jcode CLI 本地数据",
			Icon:        "jcode",
			HomePath:    "~/.jcode",
			DetectEnv:   []string{"JCODE_HOME"},
			DetectPaths: []string{"~/.jcode"},
			DetectBins:  []string{"jcode"},
			Targets: []Target{
				{ID: "client-sessions", Name: "会话记录", Desc: "客户端本地会话，删后无法再回看历史", Risk: "sensitive", Path: "~/.jcode/client_sessions"},
				{ID: "builds", Name: "构建产物", Desc: "本地构建缓存，需要时会重新构建", Risk: "regret", Path: "~/.jcode/builds"},
				{ID: "logs", Name: "日志", Desc: "运行日志，仅用于排查问题", Risk: "confirm", Path: "~/.jcode/logs"},
				{ID: "cache", Name: "缓存", Desc: "运行缓存，需要时会重新生成", Risk: "safe", Path: "~/.jcode/cache"},
			},
		},
		{
			Key:         "minimax",
			Name:        "MiniMax Code",
			Desc:        "MiniMax mcode CLI 本地数据",
			Icon:        "minimax",
			HomePath:    "~/.minimax",
			DetectEnv:   []string{"MINIMAX_DATA_DIR"},
			DetectPaths: []string{"~/.minimax"},
			DetectBins:  []string{"mcode"},
			Targets: []Target{
				{ID: "memory", Name: "记忆库", Desc: "agent 记住的长期记忆，删后需重新积累", Risk: "sensitive", Path: "~/.minimax/memory"},
				{ID: "run", Name: "运行数据", Desc: "运行期临时数据，随时可清", Risk: "safe", Path: "~/.minimax/run"},
				{ID: "cache", Name: "缓存", Desc: "运行缓存，需要时会重新生成", Risk: "safe", Path: "~/.minimax/cache"},
			},
		},
		{
			// 布局未定或无需本地清理目标的 agent：只做发现，不做清理。
			Key:         "opencode",
			Name:        "OpenCode",
			Desc:        "OpenCode CLI / 桌面端",
			Icon:        "opencode",
			HomePath:    "~/.config/opencode",
			DetectPaths: []string{"~/.config/opencode", "~/.opencode", "~/Library/Application Support/ai.opencode.desktop"},
			DetectBins:  []string{"opencode"},
		},
		{
			Key:         "goose",
			Name:        "Goose",
			Desc:        "Block Goose CLI",
			Icon:        "goose",
			HomePath:    "~/.config/goose",
			DetectPaths: []string{"~/.config/goose"},
			DetectBins:  []string{"goose"},
		},
		{
			Key:         "droid",
			Name:        "Droid (Factory)",
			Desc:        "Factory Droid CLI",
			Icon:        "droid",
			HomePath:    "~/.factory",
			DetectPaths: []string{"~/.factory"},
			DetectBins:  []string{"droid"},
		},
		{
			Key:         "crush",
			Name:        "Crush",
			Desc:        "Charm Crush CLI",
			Icon:        "crush",
			HomePath:    "~/.config/crush",
			DetectPaths: []string{"~/.config/crush"},
			DetectBins:  []string{"crush"},
		},
		// ---- 用户环境已核实 / aiidelist.com 收录的本地 AI 工具 ----
		// 说明：本机无痕迹的条目沿用官方常见目录与 Electron 通用布局；
		// 目录不存在时 installed=false，不会误报。Targets 只列缓存/日志/临时文件，
		// 会话、配置、凭据、记忆库一律不纳入清理。
		{
			Key:         "zed",
			Name:        "Zed",
			Desc:        "Zed AI 编辑器本地数据",
			HomePath:    "~/.config/zed",
			DetectPaths: []string{"~/.config/zed"},
			DetectBins:  []string{"zed"},
			DetectApps:  []string{"Zed"},
		},
		{
			Key:         "openmausbot",
			Name:        "OpenMausBot",
			Desc:        "OpenMausBot 本地工作区与运行数据",
			HomePath:    "~/.openmausbot",
			DetectPaths: []string{"~/.openmausbot"},
		},
		{
			Key:         "croli",
			Name:        "Croli",
			Desc:        "Croli AI IDE / CLI 本地数据",
			HomePath:    "~/.croli",
			DetectPaths: []string{"~/.croli", "~/Library/Application Support/Croli"},
			DetectApps:  []string{"Croli"},
			Targets: append(
				[]Target{
					{ID: "cli-cache", Name: "CLI 缓存", Desc: "CLI 运行缓存，需要时会重新生成", Risk: "safe", Path: "~/.croli/cache"},
					{ID: "cli-logs", Name: "CLI 日志", Desc: "运行日志，仅用于排查问题", Risk: "confirm", Path: "~/.croli/logs"},
				},
				electronTargets("~/Library/Application Support/Croli")...,
			),
		},
		{
			Key:         "devin",
			Name:        "Devin",
			Desc:        "Cognition Devin CLI / Desktop 本地数据",
			HomePath:    "~/.config/devin",
			DetectPaths: []string{"~/.config/devin"},
			DetectBins:  []string{"devin"},
			DetectApps:  []string{"Devin"},
		},
		{
			Key:         "deepseek-harness",
			Name:        "DeepSeek Harness",
			Desc:        "DeepSeek Harness 桌面端本地数据",
			HomePath:    "~/Library/Application Support/@deepseek-ai/dsh-desktop",
			DetectPaths: []string{"~/Library/Application Support/@deepseek-ai/dsh-desktop"},
			DetectApps:  []string{"DeepSeek Harness"},
			Targets:     electronTargets("~/Library/Application Support/@deepseek-ai/dsh-desktop"),
		},
		{
			Key:         "t3-code",
			Name:        "T3 Code",
			Desc:        "T3 Code IDE / CLI 本地数据",
			HomePath:    "~/.t3",
			DetectPaths: []string{"~/.t3", "~/Library/Application Support/t3code-v2"},
			DetectBins:  []string{"t3"},
			DetectApps:  []string{"T3 Code (Beta)", "T3 Code"},
			Targets: append(
				[]Target{
					{ID: "cli-caches", Name: "CLI 缓存", Desc: "运行缓存，需要时会重新生成", Risk: "safe", Path: "~/.t3/caches"},
					{ID: "cli-logs", Name: "CLI 日志", Desc: "运行日志，仅用于排查问题", Risk: "confirm", Path: "~/.t3/userdata/logs"},
				},
				electronTargets("~/Library/Application Support/t3code-v2")...,
			),
		},
		{
			Key:         "kiro",
			Name:        "Kiro",
			Desc:        "AWS Kiro IDE 本地数据",
			HomePath:    "~/.kiro",
			DetectPaths: []string{"~/.kiro/settings", "~/.kiro/agents"},
			DetectApps:  []string{"Kiro"},
		},
		{
			Key:         "kirocrew",
			Name:        "KiroCrew",
			Desc:        "KiroCrew 桌面端与 crew 运行数据",
			HomePath:    "~/.kiro/crew",
			DetectPaths: []string{"~/.kiro/crew", "~/Library/Application Support/kirocrew-desktop"},
			DetectApps:  []string{"KiroCrew"},
			Targets: append(
				[]Target{
					{ID: "crew-cache", Name: "运行缓存", Desc: "运行缓存，需要时会重新生成", Risk: "safe", Path: "~/.kiro/crew/cache"},
					{ID: "crew-scratch", Name: "临时运行数据", Desc: "运行期临时目录，随时可清", Risk: "safe", Path: "~/.kiro/crew/scratch"},
					{ID: "crew-diag", Name: "诊断数据", Desc: "诊断报告，仅用于排查问题", Risk: "safe", Path: "~/.kiro/crew/diag"},
					{ID: "crew-logs", Name: "运行日志", Desc: "运行日志，仅用于排查问题", Risk: "confirm", Path: "~/.kiro/crew/logs"},
				},
				electronTargets("~/Library/Application Support/kirocrew-desktop")...,
			),
		},
		{
			Key:         "comate",
			Name:        "Comate AI IDE",
			Desc:        "Comate AI IDE 本地数据",
			HomePath:    "~/Library/Application Support/Comate",
			DetectPaths: []string{"~/Library/Application Support/Comate"},
			DetectApps:  []string{"Comate"},
			Targets:     electronTargets("~/Library/Application Support/Comate"),
		},
		{
			Key:         "inscode",
			Name:        "InsCode AI IDE",
			Desc:        "InsCode AI IDE 本地数据",
			HomePath:    "~/Library/Application Support/InsCode",
			DetectPaths: []string{"~/Library/Application Support/InsCode"},
			DetectApps:  []string{"InsCode"},
			Targets:     electronTargets("~/Library/Application Support/InsCode"),
		},
		{
			Key:         "joycode",
			Name:        "JoyCode",
			Desc:        "JoyCode AI IDE 本地数据",
			HomePath:    "~/Library/Application Support/JoyCode",
			DetectPaths: []string{"~/Library/Application Support/JoyCode"},
			DetectApps:  []string{"JoyCode"},
			Targets:     electronTargets("~/Library/Application Support/JoyCode"),
		},
		{
			Key:         "github-copilot",
			Name:        "GitHub Copilot CLI",
			Desc:        "GitHub Copilot CLI 本地数据",
			HomePath:    "~/.copilot",
			DetectPaths: []string{"~/.copilot"},
			DetectBins:  []string{"copilot"},
			Targets: []Target{
				{ID: "logs", Name: "日志", Desc: "运行日志，仅用于排查问题", Risk: "confirm", Path: "~/.copilot/logs"},
			},
		},
		{
			Key:         "aider",
			Name:        "Aider",
			Desc:        "Aider pair-programming CLI / Desktop 本地数据",
			HomePath:    "~/.aider-desk",
			DetectPaths: []string{"~/.aider-desk", "~/.aider"},
			DetectBins:  []string{"aider"},
		},
		{
			Key:         "cline",
			Name:        "Cline",
			Desc:        "Cline AI 编程 Agent（IDE 扩展 / CLI）",
			HomePath:    "~/.cline",
			DetectPaths: []string{"~/.cline", "~/Library/Application Support/Cline"},
			DetectBins:  []string{"cline"},
			DetectApps:  []string{"Cline"},
		},
		{
			Key:         "roo-code",
			Name:        "Roo Code",
			Desc:        "Roo Code AI 编程 Agent（IDE 扩展 / CLI）",
			HomePath:    "~/.roo",
			DetectPaths: []string{"~/.roo", "~/Library/Application Support/Roo Code"},
			DetectBins:  []string{"roo"},
			DetectApps:  []string{"Roo Code"},
		},
		{
			Key:         "kilo-code",
			Name:        "Kilo Code",
			Desc:        "Kilo Code AI 编程 Agent（IDE 扩展 / CLI）",
			HomePath:    "~/.kilo",
			DetectPaths: []string{"~/.kilo", "~/Library/Application Support/Kilo Code"},
			DetectBins:  []string{"kilo"},
			DetectApps:  []string{"Kilo Code"},
		},
		{
			Key:         "augment",
			Name:        "Augment Code",
			Desc:        "Augment Code AI 编程 Agent（IDE 扩展 / auggie CLI）",
			HomePath:    "~/.augment",
			DetectPaths: []string{"~/.augment", "~/Library/Application Support/Augment"},
			DetectBins:  []string{"auggie"},
			DetectApps:  []string{"Augment"},
		},
		{
			Key:         "amp",
			Name:        "Amp",
			Desc:        "Amp 终端 AI 编程 Agent",
			HomePath:    "~/.config/amp",
			DetectPaths: []string{"~/.config/amp", "~/.amp"},
			DetectBins:  []string{"amp"},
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
			Icon:        "trae",
			HomePath:    base,
			DetectPaths: []string{base},
			DetectApps:  []string{v},
			Targets:     electronTargets(base),
		})
	}

	// 网站目录（aiidelist.com/zh，260 条）作为名称与描述的唯一权威。
	// 已手写条目按 slug 对齐：只覆盖 Name/Desc，保留实测检测信号与清理目标。
	bySlug := map[string]catalogEntry{}
	for _, c := range catalog {
		bySlug[c.Slug] = c
	}
	// 网站目录未收录的条目：用本机应用包 / 官网采集的真实图标，key 即资产名。
	for i := range agents {
		if _, ok := localLogos[agents[i].Key]; ok {
			agents[i].Logo = agents[i].Key
		}
	}
	covered := map[string]bool{}
	for i := range agents {
		slug, ok := handmadeSlug[agents[i].Key]
		if !ok {
			continue
		}
		c, ok := bySlug[slug]
		if !ok {
			continue
		}
		agents[i].Name = c.Name
		agents[i].Desc = c.Desc
		agents[i].Logo = slug
		covered[slug] = true
	}

	// 其余目录项追加：有桌面平台的带推导检测信号，纯云端工具仅作清单展示
	// （无检测信号 → installed=false，永不误报已安装）。
	used := map[string]bool{}
	for _, a := range agents {
		used[a.Key] = true
	}
	for _, c := range catalog {
		if covered[c.Slug] || used[c.Key] {
			continue
		}
		used[c.Key] = true
		agents = append(agents, Agent{
			Key:         c.Key,
			Name:        c.Name,
			Desc:        c.Desc,
			Logo:        c.Slug,
			HomePath:    c.HomePath,
			DetectPaths: c.Paths,
			DetectBins:  c.Bins,
			DetectApps:  c.Apps,
			CatalogOnly: c.CatalogOnly,
		})
	}
	return agents
}

// electronTargets 生成一个 Electron（VSCode 系）应用数据目录的可清理目标。
// 适用于 Cursor IDE、VS Code、Windsurf、Antigravity、TRAE 等同族布局。
func electronTargets(base string) []Target {
	return []Target{
		{ID: "cached-data", Name: "IDE 编译缓存", Desc: "各版本留下的代码缓存，旧版本的已经用不上，会重新生成", Risk: "safe", Path: base + "/CachedData"},
		{ID: "cache", Name: "内置网页缓存", Desc: "内置页面的网页缓存，需要时会重新下载", Risk: "safe", Path: base + "/Cache"},
		{ID: "code-cache", Name: "内置网页代码缓存", Desc: "内置页面的脚本编译缓存，需要时会重新生成", Risk: "safe", Path: base + "/Code Cache"},
		{ID: "gpu-cache", Name: "GPU 缓存", Desc: "渲染缓存，需要时会重新生成", Risk: "safe", Path: base + "/GPUCache"},
		{ID: "dawn-cache", Name: "图形缓存", Desc: "WebGPU 图形缓存，需要时会重新生成", Risk: "safe", Path: base + "/DawnGraphiteCache"},
		{ID: "dawn-webgpu-cache", Name: "WebGPU 缓存", Desc: "WebGPU 着色缓存，需要时会重新生成", Risk: "safe", Path: base + "/DawnWebGPUCache"},
		{ID: "vsix-cache", Name: "扩展下载缓存", Desc: "已安装扩展的安装包缓存，删后按需重新下载", Risk: "safe", Path: base + "/CachedExtensionVSIXs"},
		{ID: "logs", Name: "IDE 日志", Desc: "每次启动写下的诊断记录，正在用的那份会保留", Risk: "confirm", Path: base + "/logs"},
		{ID: "crashpad", Name: "崩溃转储", Desc: "崩溃报告，仅用于排查问题", Risk: "safe", Path: base + "/Crashpad"},
		{ID: "service-worker", Name: "离线数据", Desc: "内置页面为离线打开存下的数据，会重新缓存", Risk: "safe", Path: base + "/Service Worker"},
		{ID: "backups", Name: "代码改动快照", Desc: "Agent 改代码前存下的备份，用来撤回它的修改", Risk: "regret", Path: base + "/Backups"},
		{ID: "local-storage", Name: "界面与会话数据", Desc: "内置页面的本地存储（含对话数据），清后需重新登录", Risk: "sensitive", Path: base + "/Local Storage"},
		{ID: "web-storage", Name: "网页存储", Desc: "内置页面的网页数据（含对话数据），清后需重新登录", Risk: "sensitive", Path: base + "/WebStorage"},
	}
}

// leftoverDirs 是 agent 运行期写下、卸载后仍会留下的目录名：一个目录里
// 只剩这些（和技能安装器建的 skills/、.DS_Store）时，不算 agent 还装着
// （参考 magpie #1495：~/.codebuddy 只剩 logs/、~/.qwen 只剩 debug/）。
var leftoverDirs = map[string]bool{"logs": true, "log": true, "debug": true, "diagnostics": true, "cache": true}

// realAgentDir 报告 p 是否是一个 agent 真实在用的配置目录：目录存在，
// 且不是「只剩 skills/、.DS_Store 和卸载残留」的空壳。空目录也算（刚装好）。
func realAgentDir(p string) bool {
	st, err := os.Stat(p)
	if err != nil || !st.IsDir() {
		return false
	}
	es, err := os.ReadDir(p)
	if err != nil {
		return true // 可读性交给后续测量，这里不因权限误判
	}
	if len(es) == 0 {
		return true
	}
	for _, e := range es {
		n := e.Name()
		if n == "skills" || n == ".DS_Store" {
			continue
		}
		if e.IsDir() && leftoverDirs[strings.ToLower(n)] {
			continue
		}
		return true
	}
	return false
}

// findAppFn 是 findApp 的注入点：测试沙箱借此隔离真机 /Applications。
var findAppFn = findApp

// findApp 在 /Applications 与 ~/Applications 下找 <name>.app（仅 darwin）。
func findApp(name string) string {
	if runtime.GOOS != "darwin" {
		return ""
	}
	home, _ := os.UserHomeDir()
	for _, base := range []string{"/Applications", filepath.Join(home, "Applications")} {
		p := filepath.Join(base, name+".app")
		if st, err := os.Stat(p); err == nil && st.IsDir() {
			return p
		}
	}
	return ""
}

// detectInstalled 执行多信号检测，返回是否已安装。
func detectInstalled(home string, a Agent) bool {
	// 环境变量重定向（agent 官方支持的目录覆盖），优先级最高。
	for _, v := range a.DetectEnv {
		if p := os.Getenv(v); p != "" {
			if st, err := os.Stat(p); err == nil && st.IsDir() {
				return true
			}
		}
	}
	for _, p := range a.DetectPaths {
		if realAgentDir(expandHome(p, home)) {
			return true
		}
	}
	for _, b := range a.DetectBins {
		if _, err := exec.LookPath(b); err == nil {
			return true
		}
	}
	for _, app := range a.DetectApps {
		if findAppFn(app) != "" {
			return true
		}
	}
	return false
}

// Scan 扫描一个 agent：检测安装状态，逐目标测量大小。
// 目录不存在是常态，静默跳过；读取失败逐项容错，不中断整体。
func Scan(home string, a Agent) AgentScan { return scanWithMeasure(home, a, measure) }

func scanWithMeasure(home string, a Agent, measure func(string) (int64, int)) AgentScan {
	out := AgentScan{
		Key:       a.Key,
		Name:      a.Name,
		Desc:      a.Desc,
		Icon:      a.Icon,
		Logo:      a.Logo,
		HomePath:  a.HomePath,
		ScannedAt: time.Now(),
	}
	out.Installed = detectInstalled(home, a)
	if !out.Installed {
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
	out := make([]AgentScan, len(agents))
	// 仅在本次扫描内复用结果；目录 mtime 无法代表深层文件变化，不据此跨扫描放行。
	var mu sync.Mutex
	measurements := map[string]func() (int64, int){}
	cachedMeasure := func(path string) (int64, int) {
		path = filepath.Clean(path)
		mu.Lock()
		load := measurements[path]
		if load == nil {
			load = sync.OnceValues(func() (int64, int) { return measure(path) })
			measurements[path] = load
		}
		mu.Unlock()
		return load()
	}
	jobs := make(chan int)
	var workers sync.WaitGroup
	for i := 0; i < min(4, len(agents)); i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for i := range jobs {
				out[i] = scanWithMeasure(home, agents[i], cachedMeasure)
			}
		}()
	}
	for i := range agents {
		jobs <- i
	}
	close(jobs)
	workers.Wait()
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
