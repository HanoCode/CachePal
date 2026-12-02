package services

import (
	"github.com/HanoCode/CachePal/internal/core/explain"
	"github.com/HanoCode/CachePal/internal/core/rule"
	"github.com/HanoCode/CachePal/internal/core/scan"
)

// DTOs the frontend renders. Sizes/counts are computed here in Go and shipped
// pre-computed — the frontend never re-stats the filesystem (DESIGN.md §1).

// SourceDTO aggregates one tool/agent's cleanable items.
type SourceDTO struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Icon     string    `json:"icon"` // lucide icon key; mapped in the view
	Category string    `json:"category"`
	Vendor   string    `json:"vendor"`
	Items    []ItemDTO `json:"items"`
	WorstReg string    `json:"worstRegenerability"` // highest risk across items
}

// ItemDTO is one cleanable candidate — the checkbox unit.
type ItemDTO struct {
	ID              string   `json:"id"` // rule id, stable selection key
	Name            string   `json:"name"`
	Risk            string   `json:"risk"`           // core rule.Risk — drives UI selection rules
	Kind            string   `json:"kind"`           // core rule.Kind — neutral data-type axis
	Regenerability  string   `json:"regenerability"` // regenerable|redownload|destructive — the ONLY delete-risk axis
	Selectable      bool     `json:"selectable"`
	DefaultChecked  bool     `json:"defaultChecked"`
	SizeBytes       int64    `json:"sizeBytes"`
	ItemCount       int      `json:"itemCount"`
	LastUsedDaysAgo int64    `json:"lastUsedDaysAgo"` // -1 = unknown
	Impact          string   `json:"impact"`
	ImpactWarning   string   `json:"impactWarning,omitempty"`
	Paths           []string `json:"paths"`
	// PathSizes 是逐路径测量结果，仅用于趋势快照的目录级增长追踪。
	// 只读遥测，不参与任何清理/选择决策；>=1MB 才记录。
	PathSizes []PathSizeDTO `json:"pathSizes,omitempty"`
	// Structured impact metadata (design-baseline §2.2). Optional.
	RebuildCost       string `json:"rebuildCost,omitempty"`
	RebuildCostNote   string `json:"rebuildCostNote,omitempty"`
	RequiresNetwork   bool   `json:"requiresNetwork,omitempty"`
	Shared            bool   `json:"shared,omitempty"`
	AffectsLoginState bool   `json:"affectsLoginState,omitempty"`
	PostCleanHint     string `json:"postCleanHint,omitempty"`
	NoPathDelete      bool   `json:"noPathDelete,omitempty"`
	// Guide 是系统项的官方命令（argv 数组）。前端只回传 ruleID，
	// 后端查规则库后经提权通道执行；不经用户 shell，也不进入路径删除。
	Guide []string `json:"guide,omitempty"`
	// NeedsReview: 24h 内有修改，默认不勾选但可选。
	NeedsReview bool `json:"needsReview,omitempty"`
	// BackupHint 展示恢复来源："已备份（盘外）" / "仅回收站可恢复"。
	BackupHint string `json:"backupHint,omitempty"`
	// Explanation 是四要素说明（是什么/用途/风险/不删影响），仅供展示。
	Explanation *explain.Explanation `json:"explanation,omitempty"`
	// AIStatus 是 AI 解释状态：ok/rule_fallback/not_configured/timeout/
	// quota/connection/invalid_response/empty_response/cancelled/unknown。
	// 前端据此区分失败态；空值表示未尝试 AI。
	AIStatus string `json:"aiStatus,omitempty"`
	// AIError 是可展示的简短错误原因（不含敏感信息）。
	AIError string `json:"aiError,omitempty"`
}

// PathSizeDTO is one measured path carried into trend snapshots.
type PathSizeDTO struct {
	Path  string `json:"path"`
	Bytes int64  `json:"bytes"`
	Count int    `json:"count"`
}

func pathSizesDTO(in []scan.PathSize) []PathSizeDTO {
	if len(in) == 0 {
		return nil
	}
	out := make([]PathSizeDTO, len(in))
	for i, p := range in {
		out[i] = PathSizeDTO{Path: p.Path, Bytes: p.Bytes, Count: p.Count}
	}
	return out
}

// Regenerability is the frontend's single delete-risk axis: regenerable (auto
// rebuilt) → redownload (re-fetchable but costs bandwidth/time) → destructive
// (gone for good). It is derived from the core Risk so the UI and the engine
// never disagree about how risky an item is.
type Regenerability string

const (
	Regenerable Regenerability = "regenerable"
	Redownload  Regenerability = "redownload"
	Destructive Regenerability = "destructive"
)

// DiskDTO is the dashboard disk meter. Total/Free come from the real volume
// (services/disk_*.go); Reclaimable is the scanned non-protected cache total.
type DiskDTO struct {
	Label            string `json:"label"`
	TotalBytes       int64  `json:"totalBytes"`
	FreeBytes        int64  `json:"freeBytes"`
	ReclaimableBytes int64  `json:"reclaimableBytes"`
}

// ScanSkippedDTO is one path the scanner could not measure.
type ScanSkippedDTO struct {
	Path   string `json:"path"`
	Reason string `json:"reason"` // permissionDenied | readErrors | excluded
}

// ScanCoverageDTO is the scan-side evidence for paths left out of the result.
// Counts are FULL totals; Items is capped by the scanner, so Truncated tells
// the UI that more paths exist than the ones it can list.
type ScanCoverageDTO struct {
	SkippedCount     int              `json:"skippedCount"`
	PermissionDenied int              `json:"permissionDenied"`
	ReadErrors       int              `json:"readErrors"`
	Excluded         int              `json:"excluded"`
	Truncated        bool             `json:"truncated"`
	Items            []ScanSkippedDTO `json:"items,omitempty"`
}

// SummaryDTO is the dashboard payload.
type SummaryDTO struct {
	Disk             DiskDTO     `json:"disk"`
	Sources          []SourceDTO `json:"sources"`
	ReclaimableBytes int64       `json:"reclaimableBytes"`
	ScannedAt        string      `json:"scannedAt"`
	// Cancelled 标记本次扫描被用户中断；此时其余字段为空，前端须丢弃结果、
	// 保留上次扫描快照，不写历史。
	Cancelled bool `json:"cancelled,omitempty"`
	// Coverage is present only when the scan recorded exclusions. Old persisted
	// results have no such field and deserialize to nil.
	Coverage *ScanCoverageDTO `json:"coverage,omitempty"`
}

// CleanOptions carries the per-run confirmations the frontend must collect
// before anything can be deleted. The backend treats missing confirmation as
// an unsafe request, even if a global "don't ask" setting is enabled.
type CleanOptions struct {
	ConfirmMeasureOnly bool `json:"confirmMeasureOnly"`
	ConfirmSensitive   bool `json:"confirmSensitive"`
	ConfirmPermanent   bool `json:"confirmPermanent"`
}

// CleanResultDTO is the outcome of one clean run, plus an undo token.
type CleanResultDTO struct {
	TaskID       string         `json:"taskId"`
	Reclaimed    int64          `json:"reclaimed"`
	DeletedCount int            `json:"deletedCount"`
	SkippedCount int            `json:"skippedCount"`
	FailedCount  int            `json:"failedCount"`
	Results      []CleanItemDTO `json:"results"`
	// Method is the method actually selected for this run.
	Method string `json:"method"`
	// Undoable is true only when the run used trash and its undo ledger was
	// persisted. Permanent runs and failed ledger writes are not undoable.
	Undoable bool `json:"undoable"`
	// SpaceReconcile 对比清理前后 df 的可用空间：预估来自候选体积，实际来自卷。
	SpaceReconcile *SpaceReconcileDTO `json:"spaceReconcile,omitempty"`
}

// SpaceReconcileDTO reports the difference between estimated and actual
// reclaimed space. A negative Actual means other processes wrote to the
// volume during the run; shared blocks and OS reserves are other causes.
type SpaceReconcileDTO struct {
	EstimatedBytes int64  `json:"estimatedBytes"`
	ActualBytes    int64  `json:"actualBytes"`
	Note           string `json:"note,omitempty"`
}

// CleanItemDTO is one item's outcome within a clean run.
type CleanItemDTO struct {
	RuleID string `json:"ruleId"`
	Status string `json:"status"` // deleted | skipped | failed
	Note   string `json:"note,omitempty"`
}

// AgentStatsDTO is the per-agent breakdown for the Agents view. Byte totals
// are split by data class; a nil-typed pointer isn't used — the frontend
// distinguishes "no data of this kind" via the zero value plus Kind presence.
type AgentStatsDTO struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Icon string `json:"icon"`
	// Byte totals per data class. A class with no data is 0; the frontend
	// renders 0 as "none" rather than distinguishing null.
	SessionBytes int64  `json:"sessionBytes"`
	CacheBytes   int64  `json:"cacheBytes"`
	ModelBytes   int64  `json:"modelBytes"`
	TotalBytes   int64  `json:"totalBytes"`
	WorstReg     string `json:"worstRegenerability"`
}

// HistoryDTO is one completed clean run for the History view.
type HistoryDTO struct {
	ID             string         `json:"id"`
	StartedAt      string         `json:"startedAt"`
	ReclaimedBytes int64          `json:"reclaimedBytes"`
	DeletedCount   int            `json:"deletedCount"`
	SkippedCount   int            `json:"skippedCount"`
	FailedCount    int            `json:"failedCount"`
	Method         string         `json:"method"`
	Results        []CleanItemDTO `json:"results"`
	// SpaceReconcile persists the pre/post volume comparison, so the history
	// page can show predicted vs actual even after a restart.
	SpaceReconcile *SpaceReconcileDTO `json:"spaceReconcile,omitempty"`
	// Snapshot and SnapshotCount are loaded from the on-disk undo ledger when
	// history is read. They are not stored in the history file itself.
	Snapshot      []CleanSnapshotEntryDTO `json:"snapshot,omitempty"`
	SnapshotCount int                     `json:"snapshotCount,omitempty"`
	// Undoable reports whether this run can still be reversed from the trash.
	Undoable bool   `json:"undoable"`
	Source   string `json:"source,omitempty"`
}

// regenerabilityFor maps a core Risk onto the frontend's single delete-risk
// axis. safe → regenerable (auto rebuilt); sensitive/regret → redownload
// (re-fetchable but costly); confirm/unknown → destructive (gone for good).
// protected/measure_only are never offered, so they default to destructive.
func regenerabilityFor(r rule.Risk) Regenerability {
	switch r {
	case rule.RiskSafe:
		return Regenerable
	case rule.RiskSensitive, rule.RiskRegret:
		return Redownload
	default:
		return Destructive
	}
}

// regenFor refines the risk-derived regenerability with the rule's own
// `regenerable` flag: a `confirm`-risk rule that declares itself cheaply
// regenerable (generic OS caches) is redownload, not destructive. The Risk
// still governs selection; this only corrects the DISPLAY color.
func regenFor(c scan.Candidate, derived Regenerability) Regenerability {
	if c.Regenerable && derived == Destructive && c.Risk == rule.RiskConfirm {
		return Redownload
	}
	return derived
}

// iconFor maps a core Kind to a lucide icon key the frontend view resolves.
// Agents get a bot glyph; the rest map to a category-appropriate icon.
func iconFor(kind string) string {
	switch kind {
	case "session", "model":
		return "Bot"
	case "log":
		return "FileText"
	case "temp":
		return "Timer"
	default:
		return "Package"
	}
}

// toSummary converts a core scan.Plan into the frontend DTO. It groups by rule
// (each rule → one ItemDTO under a source derived from its data type).
func toSummary(plan *scan.Plan, scannedAt string) SummaryDTO {
	bySource := map[string]*SourceDTO{}
	var order []string

	var reclaimable int64
	regenRank := map[Regenerability]int{Regenerable: 0, Redownload: 1, Destructive: 2}
	for _, c := range plan.Candidates {
		src, ok := bySource[c.RuleID]
		regen := regenerabilityFor(c.Risk)
		if !ok {
			src = &SourceDTO{
				ID:       c.RuleID,
				Name:     c.Name,
				Icon:     iconFor(string(c.Kind)),
				Category: c.Category,
				Vendor:   c.Vendor,
			}
			bySource[c.RuleID] = src
			order = append(order, c.RuleID)
		}
		// Track the highest-risk regenerability across the source's items — it
		// drives the row badge.
		if r, ok := regenRank[regen]; ok {
			if cur, has := regenRank[Regenerability(src.WorstReg)]; !has || r > cur {
				src.WorstReg = string(regen)
			}
		}
		src.Items = append(src.Items, ItemDTO{
			ID:                c.RuleID,
			Name:              c.Name,
			Risk:              string(c.Risk),
			Kind:              string(c.Kind),
			Regenerability:    string(regenFor(c, regen)),
			Selectable:        c.Selectable(),
			DefaultChecked:    c.Selected,
			SizeBytes:         c.SizeBytes,
			ItemCount:         c.ItemCount,
			LastUsedDaysAgo:   c.NewestDaysAgo,
			Impact:            c.Impact,
			ImpactWarning:     c.ImpactWarning,
			Paths:             c.Paths,
			PathSizes:         pathSizesDTO(c.PathSizes),
			RebuildCost:       c.RebuildCost,
			RebuildCostNote:   c.RebuildCostNote,
			RequiresNetwork:   c.RequiresNetwork,
			Shared:            c.Shared,
			AffectsLoginState: c.AffectsLoginState,
			PostCleanHint:     c.PostCleanHint,
			NoPathDelete:      c.NoPathDelete,
			Guide:             c.Guide,
			NeedsReview:       c.NeedsReview,
			Explanation: func() *explain.Explanation {
				e := explain.FromRule(explain.Meta{
					Name: c.Name, Kind: string(c.Kind), Risk: string(c.Risk),
					Category: c.Category, SizeMB: c.SizeBytes >> 20, ItemCount: c.ItemCount,
					Impact: c.Impact, AgeDays: c.NewestDaysAgo,
					RebuildCost: c.RebuildCost, RebuildCostNote: c.RebuildCostNote,
					RequiresNetwork: c.RequiresNetwork, Shared: c.Shared,
					AffectsLoginState: c.AffectsLoginState, PostCleanHint: c.PostCleanHint,
				})
				return &e
			}(),
		})
		if c.Risk != rule.RiskSensitive && c.Risk != rule.RiskProtected {
			reclaimable += c.SizeBytes
		}
	}

	sources := make([]SourceDTO, 0, len(order))
	for _, id := range order {
		sources = append(sources, *bySource[id])
	}
	total, free, ok := diskStats()
	label := diskLabel()
	if !ok {
		label = "系统盘"
	}
	summary := SummaryDTO{
		Disk: DiskDTO{
			Label:            label,
			TotalBytes:       total,
			FreeBytes:        free,
			ReclaimableBytes: reclaimable,
		},
		Sources:          sources,
		ReclaimableBytes: reclaimable,
		ScannedAt:        scannedAt,
	}
	summary.Coverage = coverageFromPlan(plan)
	return summary
}

// coverageFromPlan converts scan-side exclusions into the UI evidence DTO.
func coverageFromPlan(plan *scan.Plan) *ScanCoverageDTO {
	if plan == nil || (len(plan.Skipped) == 0 && len(plan.SkipCounts) == 0) {
		return nil
	}
	c := &ScanCoverageDTO{
		PermissionDenied: plan.SkipCounts[scan.SkipPermissionDenied],
		ReadErrors:       plan.SkipCounts[scan.SkipReadErrors],
		Excluded:         plan.SkipCounts[scan.SkipExcluded],
	}
	c.SkippedCount = c.PermissionDenied + c.ReadErrors + c.Excluded
	// A hand-built Plan (tests) may carry items without counts.
	if c.SkippedCount < len(plan.Skipped) {
		c.SkippedCount = len(plan.Skipped)
	}
	for _, sk := range plan.Skipped {
		c.Items = append(c.Items, ScanSkippedDTO{Path: sk.Path, Reason: sk.Reason})
	}
	c.Truncated = c.SkippedCount > len(c.Items)
	return c
}
