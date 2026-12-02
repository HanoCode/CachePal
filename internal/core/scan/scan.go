package scan

import (
	"github.com/HanoCode/CachePal/internal/core/identity"
	"github.com/HanoCode/CachePal/internal/core/rule"
)

// Candidate is one cleanable item produced by the scanner.
type Candidate struct {
	// RuleID is the rule that produced this candidate.
	RuleID string
	// Name is the human-readable rule name.
	Name string `json:"name"`
	// Risk classifies how safe this target is. It is the single semantic that
	// decides whether the candidate is default-selected, merely offered, or
	// structurally locked (see rule.Risk).
	Risk rule.Risk `json:"risk"`
	// Kind describes what the data IS, independent of which agent owns it.
	Kind rule.Kind `json:"kind"`
	// Category 与 Vendor 来自规则，用于汇总页按归属分组、按品牌取 logo。
	Category string `json:"category"`
	Vendor   string `json:"vendor"`
	// Paths are the concrete paths measured for this candidate. They remain the
	// display/drill-down roots; ExecutePaths is the authoritative deletion set.
	Paths []string `json:"paths"`
	// PathMode preserves the rule's deletion semantics. In particular,
	// PathModeContents must keep Paths as roots and delete ExecutePaths only.
	PathMode rule.PathMode `json:"pathMode,omitempty"`
	// ExecutePaths contains the exact paths the executor may touch. For whole
	// and glob rules it mirrors Paths; for contents rules it contains the safe
	// children expanded at scan time.
	ExecutePaths []string `json:"executePaths,omitempty"`
	// Command is the validated argv from a command-based rule. When non-empty,
	// the executor runs it instead of performing path deletion.
	Command []string `json:"command,omitempty"`
	// SizeBytes is the total measured size across Paths.
	SizeBytes int64 `json:"sizeBytes"`
	// ItemCount is the number of files/dirs measured.
	ItemCount int `json:"itemCount"`
	// Regenerable indicates whether the data can be recreated.
	Regenerable bool `json:"regenerable"`
	// Impact is the human-readable explanation shown in the UI.
	Impact string `json:"impact"`
	// ImpactWarning 当用户选中该条目时将显示的警告/后果描述。
	// 当 ImpactWarning 非空时，UI 将在清理确认前显示该警告块。
	ImpactWarning string `json:"impactWarning,omitempty"`
	// Structured impact metadata from the rule (design-baseline §2.2).
	// All optional; the UI falls back to Impact when unset.
	RebuildCost       string `json:"rebuildCost,omitempty"`
	RebuildCostNote   string `json:"rebuildCostNote,omitempty"`
	RequiresNetwork   bool   `json:"requiresNetwork,omitempty"`
	Shared            bool   `json:"shared,omitempty"`
	AffectsLoginState bool   `json:"affectsLoginState,omitempty"`
	PostCleanHint     string `json:"postCleanHint,omitempty"`
	// NoPathDelete: system-critical locations that may only be measured and
	// guided to an official command, never deleted by path.
	NoPathDelete bool `json:"noPathDelete,omitempty"`
	// Selected is the checkbox state. It is derived from Risk.DefaultSelected()
	// unless an explicit rule-level override applies. Non-selectable risks
	// (protected/unknown/measure_only) are always false.
	Selected bool `json:"selected"`
	// HookName is the optional name of a clean.Hook registered for this
	// rule (e.g. "npm"). Empty for rules that need no custom logic. The
	// scanner copies it from the rule so the executor can invoke the hook
	// by name without re-loading the rule registry.
	HookName string `json:"hook,omitempty"`
	// Identity is a frozen snapshot of Paths taken at scan time. The executor
	// re-verifies it before deleting (TOCTOU defence): if a file drifted or was
	// replaced between scan and clean, that path is aborted, not deleted.
	Identity []identity.FileIdentity `json:"-"`
	// Guide 是仅用于展示的官方命令（argv 数组），供 measure_only 项引导用户在终端执行。
	// CachePal 从不执行它。
	Guide []string `json:"guide,omitempty"`
	// NeedsReview 表示候选在 24h 内有修改（safety.VerdictNeedsReview）。
	// 它不阻止清理，但会把默认勾选降为 false，避免误删进行中的工作。
	NeedsReview bool `json:"needsReview,omitempty"`
	// NewestDaysAgo 是候选路径中最新一次修改距今天数（-1 = 未知）。
	// 用于前端时间桶筛选；与 NeedsReview 共用同一套 mtime 事实。
	NewestDaysAgo int64 `json:"newestDaysAgo"`
	// ConfirmedMeasureOnly 表示用户已对 measure_only 项完成二次确认。
	// 仅执行期使用（json:"-" 不下发前端），由 services / CLI 在用户确认后置位；
	// policy 与 clean 都会校验它，未经确认的 measure_only 一律拒绝。
	ConfirmedMeasureOnly bool `json:"-"`
	// PathSizes 是逐路径测量结果，供趋势快照做目录级增长追踪。
	// 只读遥测，不参与清理决策；仅记录 >= PathSizeMinBytes 的路径以控制体积。
	PathSizes []PathSize `json:"pathSizes,omitempty"`
}

// PathSizeMinBytes is the minimum measured size for a path to be kept in
// PathSizes (1 MiB). Smaller paths are noise for growth tracking.
const PathSizeMinBytes int64 = 1 << 20

// PathSize is one measured path's size, used for directory-level growth trend.
type PathSize struct {
	Path  string `json:"path"`
	Bytes int64  `json:"bytes"`
	Count int    `json:"count"`
}

// ExecutionPaths returns the authoritative paths the executor may touch.
// ExecutePaths is authoritative when present, including an explicitly empty
// slice; older candidates fall back to Paths.
func (c Candidate) ExecutionPaths() []string {
	if c.ExecutePaths != nil {
		return c.ExecutePaths
	}
	return c.Paths
}

// Selectable reports whether the user may toggle this candidate at all. It is
// enforced here and mirrors rule.Risk.Selectable(), so no UI or CLI path can
// unlock a protected/unknown item. measure_only 可选，但删除需二次确认。
func (c Candidate) Selectable() bool { return c.Risk.Selectable() }

// Skip reason categories. Stable strings so the UI can group and localise
// them without depending on Go error text.
const (
	SkipPermissionDenied = "permissionDenied"
	SkipReadErrors       = "readErrors"
	SkipExcluded         = "excluded"
)

// Skipped is one path the scanner could not measure. Path is the concrete
// filesystem path (not a rule id); Reason is one of the Skip* constants.
type Skipped struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// Measured is the raw per-rule measurement before UI filters (size range,
// recent-days). It is the factual basis for rule hit-rate statistics: a rule
// that found bytes still "hit" even if the user's current filter hides it.
type Measured struct {
	RuleID string `json:"ruleId"`
	Name   string `json:"name,omitempty"`
	Bytes  int64  `json:"bytes"`
	Items  int    `json:"items"`
}

// Plan is the full scan result: candidates grouped for UI display.
type Plan struct {
	Candidates []Candidate
	// Measured records every rule that produced measurable content in this
	// scan, independent of later candidate filtering.
	Measured []Measured `json:"measured,omitempty"`
	// TotalBytes is the sum of selected candidates.
	TotalBytes int64
	// TotalSelected is the count of selected candidates.
	TotalSelected int
	// Skipped is capped evidence; SkipCounts holds the FULL per-reason totals
	// so the UI reports exact numbers even when the list is truncated.
	Skipped    []Skipped
	SkipCounts map[string]int
}

// NewPlan derives totals from a candidate list.
func NewPlan(candidates []Candidate) *Plan {
	p := &Plan{Candidates: candidates}
	for _, c := range candidates {
		if c.Selected {
			p.TotalBytes += c.SizeBytes
			p.TotalSelected++
		}
	}
	return p
}
