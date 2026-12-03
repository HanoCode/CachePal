package rule

// Risk classifies how safe a cleanup target is. It is the single most
// important semantic in the engine: it is the only thing that decides whether
// a candidate is default-selected, merely offered, or structurally locked
// against selection. UI, CLI, plan and clean must all agree on this.
//
// This is modeled on SenseScrub's five-tier risk plus two structural
// "never-selectable" buckets (unknown, measure_only).
type Risk string

const (
	// RiskProtected: config, credentials, keys, the plugin/skill itself, the
	// version in active use. Never offered as a cleanup candidate; the UI
	// locks it.
	RiskProtected Risk = "protected"

	// RiskSensitive: session history, local models, VM images. Offered but
	// never default-selected; recent items (within a recency window) are
	// additionally protected.
	RiskSensitive Risk = "sensitive"

	// RiskRegret: cheaply regenerated or re-downloaded (prompt history, file
	// snapshots, generated images). Offered, not default-selected.
	RiskRegret Risk = "regret"

	// RiskConfirm: logs, old versions, temp files. Offered, not default-selected.
	RiskConfirm Risk = "confirm"

	// RiskSafe: pure cache that regenerates automatically. Default-selected.
	RiskSafe Risk = "safe"

	// RiskUnknown: looks AI-related but matches no rule. Listed with its size
	// so nothing is hidden, but never offered as a cleanup candidate.
	RiskUnknown Risk = "unknown"

	// RiskMeasureOnly: model weights / shared blob layers (Ollama, Hugging
	// Face, LM Studio, oMLX). The largest reclaimable pool on disk. By explicit
	// user choice these are selectable and cleanable by path (trash first, so
	// reversible); a non-empty Guide still shows the official command as the
	// recommended alternative. They must never carry a Command: only Guide is
	// allowed, and it is display-only.
	RiskMeasureOnly Risk = "measure_only"
)

// Selectable reports whether a target of this risk may be selected by the
// user at all. protected / unknown 结构性不可选——在领域层强制，任何 UI/CLI
// 路径都无法解锁。measure_only 经用户二次确认后可选：这里放开勾选，删除仍
// 必须在 clean.Execute 通过 confirmMeasureOnly 闸门，且 safety（受保护名/路径、
// 符号链接、回收站）照常生效。
func (r Risk) Selectable() bool {
	switch r {
	case RiskProtected, RiskUnknown:
		return false
	default:
		return true
	}
}

// NeedsSecondConfirm reports whether a risk needs an explicit second
// confirmation before deletion. measure_only（模型权重/共享 blob）删除可能
// 破坏 digest 索引或移除仍在使用的模型，故独立于普通清单确认再确认一次。
func (r Risk) NeedsSecondConfirm() bool {
	return r == RiskMeasureOnly
}

// AllowsCommand reports whether a rule of this risk may declare an automatic
// Command. MeasureOnly stays display/guidance-only: Guide is shown for manual
// use, never executed by CachePal.
func (r Risk) AllowsCommand() bool {
	switch r {
	case RiskProtected, RiskUnknown, RiskMeasureOnly:
		return false
	default:
		return true
	}
}

// DefaultSelected reports the initial checkbox state for a target of this
// risk. Only RiskSafe is pre-selected, mirroring the engine's "safe by
// default" rule. A rule/target can override this downward (see
// SelectedDefault on Candidate) when regeneration is expensive.
func (r Risk) DefaultSelected() bool { return r == RiskSafe }

// Rank 返回风险等级的「保护强度」，数值越大越不可随意删除。
//
// 用于跨来源合并规则时的单调性判定（见 MergeInto）：自定义规则或远程规则包
// 可以改写内置规则，但绝不能把内置风险「降级」——否则一份外来 TOML 就能把
// sensitive 的会话历史改成 safe，让 MCP/CLI 在无二次确认的情况下删除它。
//
// 顺序依据：protected 永不删除 > sensitive（会话历史、本地模型）> regret >
// measure_only > confirm > safe。measure_only 排在 confirm 之前：它有独立的
// 二次确认弹窗，不该被普通 confirm 覆盖而丢掉那次确认。
func (r Risk) Rank() int {
	switch r {
	case RiskProtected:
		return 6
	case RiskSensitive:
		return 5
	case RiskRegret:
		return 4
	case RiskMeasureOnly:
		return 3
	case RiskConfirm:
		return 2
	case RiskUnknown:
		// unknown 不可选，保护强度高于所有可清理等级，但低于 protected：
		// 它表示「看起来是 AI 相关但没命中规则」，仍是可解释项。
		return 1
	default:
		// safe 与任何未知取值都视为最低保护强度。
		return 0
	}
}

// weakerThan 报告 r 是否比 other 更宽松（保护强度更低）。
func (r Risk) weakerThan(other Risk) bool { return r.Rank() < other.Rank() }

// Kind describes what a piece of data IS, independent of which agent it
// belongs to. It drives UI grouping, the tag system, and per-kind safety rules
// (e.g. a credential is protected no matter which agent owns it).
type Kind string

const (
	KindSession   Kind = "session"    // conversation / transcript history
	KindPlugin    Kind = "plugin"     // plugin / marketplace cache
	KindSkill     Kind = "skill"      // the skill itself (protected) vs its runtime cache
	KindMCP       Kind = "mcp"        // MCP server cache, npx/uv temp packages
	KindCodegraph Kind = "codegraph"  // codegraph index directory
	KindDepCache  Kind = "depcache"   // npm/pnpm/uv/pip/go/cargo dependency caches
	KindLog       Kind = "log"        // logs, crash dumps
	KindTemp      Kind = "temp"       // temp dirs, computer-use scratch
	KindWorktree  Kind = "worktree"   // code worktree; skip if it has uncommitted changes
	KindModel     Kind = "model"      // model weights (protected)
	KindConfig    Kind = "config"     // config files (protected)
	KindCred      Kind = "credential" // credentials / keys (protected)
	KindSnapshot  Kind = "snapshot"   // file snapshots used for undo/rollback
	KindVersion   Kind = "version"    // old builds / updater leftovers
	KindOther     Kind = "other"
)

// PathMode controls how a path-based rule deletes its target.
type PathMode string

const (
	PathModeContents PathMode = "contents" // clear contents, keep the directory
	PathModeWhole    PathMode = "whole"    // remove the entire directory
	PathModeGlob     PathMode = "glob"     // match glob pattern under each path
)

// Rule is one declarative cleanup rule loaded from a TOML file.
//
// A rule is either path-based (Paths + Mode) or command-based (Command).
// Paths are always used for size measurement during scan, even when
// Command is set, so the UI can show real numbers before running a command.
type Rule struct {
	ID          string   `toml:"id"`
	Name        string   `toml:"name"`
	Risk        Risk     `toml:"risk"`
	Regenerable bool     `toml:"regenerable"`
	Platforms   []string `toml:"platforms"` // darwin | linux | windows; empty = all
	Kind        Kind     `toml:"kind"`
	// LegacyDataType accepts the pre-existing `data_type` key so existing rule
	// files keep working; it is folded into Kind (see Kind()).
	LegacyDataType string   `toml:"data_type"`
	Impact         string   `toml:"impact"`
	Apps           []string `toml:"apps"`
	MinMB          int      `toml:"min_mb"` // only recommend if size >= this

	// Structured impact metadata (design-baseline §2.2). All fields are
	// optional; empty/false means the UI falls back to the Impact text.
	// RebuildCost is one of low | medium | high; RebuildCostNote carries the
	// typical description (e.g. "首次构建约慢 3 倍").
	RebuildCost       string `toml:"rebuild_cost"`
	RebuildCostNote   string `toml:"rebuild_cost_note"`
	RequiresNetwork   bool   `toml:"requires_network"`
	Shared            bool   `toml:"shared"`
	AffectsLoginState bool   `toml:"affects_login_state"`
	PostCleanHint     string `toml:"post_clean_hint"`

	// ImpactWarning 当用户选中该条目时将显示的警告/后果描述。
	// 当 ImpactWarning 非空时，UI 将在清理确认前显示该警告块，
	// 即使 Rule 中的 Impact 也会随候选项一起传递。此字段旨在替代
	// FluentCleaner 的 Warning 字段，提供更安全的清理前提示。
	ImpactWarning string `toml:"impact_warning"`

	// ImpactConfirmRequired 当用户确认后是否需要二次确认。
	// 当该字段为 true 时，UI 将在删除前再次弹出确认对话框，
	// 增加一层安全防护，避免误操作。
	ImpactConfirmRequired bool `toml:"impact_confirm_required"`

	// NoPathDelete forbids path-based deletion even after the measure_only
	// second confirmation. For system-critical locations (WinSxS, privileged
	// package stores) that must only be handled through Guide. policy and
	// clean enforce it independently of the rule file.
	NoPathDelete bool `toml:"no_path_delete"`

	// DefaultSelectedOverride, when non-nil, overrides Risk.DefaultSelected()
	// for this rule. Used for safe-tier items whose regeneration is expensive.
	DefaultSelectedOverride *bool `toml:"-"`

	// Category 是归属大类（agent / devenv / devtool / browser / system），仅用于汇总页分组展示。
	Category string `toml:"category"`
	// Vendor 是品牌标识（如 claude、codex、vscode），前端据此取对应的 logo。
	Vendor string `toml:"vendor"`

	// Path-based cleanup fields
	Mode    PathMode `toml:"mode"`
	Paths   []string `toml:"paths"`
	Exclude []string `toml:"exclude"`

	// Command-based cleanup fields; when set, cleanup runs this argv array
	// instead of file operations. No shell interpolation is performed.
	Command []string `toml:"command"`

	// Guide 是官方命令（argv 数组）。系统项可经 elevate 通道在二次确认后执行，
	// 但不进入 policy→clean 路径删除流水线，也不经用户 shell。
	Guide []string `toml:"guide"`

	// NeedsOptIn marks rules that must stay hidden until the user explicitly
	// enables that coverage area (e.g. agent session history). The risk gates
	// still apply; this only controls whether the rule participates in a scan.
	NeedsOptIn bool `toml:"needs_opt_in"`

	// MinAgeDays is a rule-level retention window that overrides the global
	// keepRecentDays when set. 0 means use the global value.
	MinAgeDays int `toml:"min_age_days"`

	// CohortWith lists rule IDs that must be cleaned in the same run so
	// dependent indexes stay consistent (e.g. Codex sessions + index).
	CohortWith []string `toml:"cohort_with"`

	// Hook is an optional name linking this rule to a clean.Hook registered
	// in Go code (e.g. "npm"). This is the stable bridge between declarative
	// data and procedural logic: rules without a hook need no Go code, rules
	// that need a pre-check or post-run step declare the hook name here and
	// the engine invokes the registered hook by that name. Empty means no
	// custom logic. See internal/core/clean/hook.go.
	Hook string `toml:"hook"`

	// Discover 字段：路径无法用固定位置描述、需在用户目录下按标记文件查找时使用（如 Rust 项目的 target/）。
	// DiscoverRoots 为搜索根目录，DiscoverMarker 为标记文件名，DiscoverSubdir 为要测量的子目录，
	// DiscoverDepth 为最大搜索深度（0 时取默认值）。
	DiscoverRoots  []string `toml:"discover_roots"`
	DiscoverMarker string   `toml:"discover_marker"`
	DiscoverSubdir string   `toml:"discover_subdir"`
	DiscoverDepth  int      `toml:"discover_depth"`
}

// AppliesToPlatform reports whether the rule applies on the given platform
// (values from runtime.GOOS: darwin, linux, windows).
func (r Rule) AppliesToPlatform(goos string) bool {
	if len(r.Platforms) == 0 {
		return true
	}
	for _, p := range r.Platforms {
		if p == goos {
			return true
		}
	}
	return false
}

// EffectiveCategory 返回规则的归属大类；未声明时归为 other。
func (r Rule) EffectiveCategory() string {
	if r.Category != "" {
		return r.Category
	}
	return "other"
}

// IsDiscovered 报告该规则是否通过标记文件在用户目录下查找路径（如 Rust 项目的 target/）。
func (r Rule) IsDiscovered() bool {
	return len(r.DiscoverRoots) > 0 || r.DiscoverMarker != "" || r.DiscoverSubdir != ""
}

// IsCommandBased reports whether cleanup should invoke a command.
func (r Rule) IsCommandBased() bool {
	return len(r.Command) > 0
}

// EffectiveKind resolves the rule's Kind. Rule files may declare `kind`
// directly; if absent, it is derived from the legacy `data_type` key so
// existing rules keep working without edits.
func (r Rule) EffectiveKind() Kind {
	if r.Kind != "" {
		return r.Kind
	}
	switch LegacyDataType(r.LegacyDataType) {
	case LegacySession:
		return KindSession
	case LegacyCache:
		return KindDepCache
	case LegacyLog:
		return KindLog
	case LegacyModel:
		return KindModel
	default:
		return KindOther
	}
}

// LegacyDataType mirrors the pre-Kind `data_type` vocabulary.
type LegacyDataType string

const (
	LegacySession LegacyDataType = "session"
	LegacyCache   LegacyDataType = "cache"
	LegacyLog     LegacyDataType = "log"
	LegacyModel   LegacyDataType = "model"
	LegacyGeneric LegacyDataType = "generic"
)
