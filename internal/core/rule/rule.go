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
	// Face, LM Studio, oMLX). The largest reclaimable pool on disk, but never
	// deleted by path: Ollama's blobs/manifests carry a digest index shared
	// across tags, and hard-linked layers are referenced by multiple tools —
	// hand-deleting breaks the index or removes a model you meant to keep.
	// Strategy B: read-only measurement + guide the user to an official
	// command (`ollama rm` / `hf cache rm`). Structurally non-selectable, so
	// it can never enter the policy→clean deletion pipeline.
	RiskMeasureOnly Risk = "measure_only"
)

// Selectable reports whether a target of this risk may be selected by the
// user at all. Protected, Unknown and MeasureOnly are structurally
// non-selectable — this constraint is enforced here, in the domain layer, so
// no UI or CLI path can accidentally unlock them.
func (r Risk) Selectable() bool {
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

	// DefaultSelectedOverride, when non-nil, overrides Risk.DefaultSelected()
	// for this rule. Used for safe-tier items whose regeneration is expensive.
	DefaultSelectedOverride *bool `toml:"-"`

	// Path-based cleanup fields
	Mode    PathMode `toml:"mode"`
	Paths   []string `toml:"paths"`
	Exclude []string `toml:"exclude"`

	// Command-based cleanup fields; when set, cleanup runs this argv array
	// instead of file operations. No shell interpolation is performed.
	Command []string `toml:"command"`

	// Guide 是仅用于展示的官方命令（argv 数组），供 measure_only 项引导用户在终端执行。
	// CachePal 永不执行它：不经过 shell，也不进入 policy→clean 删除流水线。
	Guide []string `toml:"guide"`

	// Hook is an optional name linking this rule to a clean.Hook registered
	// in Go code (e.g. "npm"). This is the stable bridge between declarative
	// data and procedural logic: rules without a hook need no Go code, rules
	// that need a pre-check or post-run step declare the hook name here and
	// the engine invokes the registered hook by that name. Empty means no
	// custom logic. See internal/core/clean/hook.go.
	Hook string `toml:"hook"`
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
