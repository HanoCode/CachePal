package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/HanoCode/CachePal/internal/core/attribution"
	"github.com/HanoCode/CachePal/internal/core/clean"
	"github.com/HanoCode/CachePal/internal/core/projects"
	"github.com/HanoCode/CachePal/internal/core/rule"
	"github.com/HanoCode/CachePal/internal/core/rulelint"
	"github.com/HanoCode/CachePal/internal/core/rulestats"
	"github.com/HanoCode/CachePal/internal/core/scan"
	"github.com/HanoCode/CachePal/internal/core/space"
	"github.com/HanoCode/CachePal/internal/core/state"
)

// scanTimeout 是单次工具调用的上限。全盘扫描在慢盘上可能超过 10 分钟，
// 这里与 CLI 保持一致。
const scanTimeout = 10 * time.Minute

// maxCleanRules 是一次 clean 调用允许的规则数上限，防止 agent 用一次调用
// 把整张规则表倒进执行器。
const maxCleanRules = 40

// toolDef 是 tools/list 返回的工具描述。
type toolDef struct {
	Name        string         `json:"name"`
	Title       string         `json:"title,omitempty"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	Annotations map[string]any `json:"annotations,omitempty"`
}

// toolHandler 是工具实现。返回 error 时以 isError=true 交给模型，
// 而不是协议层错误。
type toolHandler func(s *Server, ctx context.Context, args json.RawMessage) (any, error)

var toolHandlers = map[string]toolHandler{
	"cachepal_scan":        (*Server).toolScan,
	"cachepal_plan":        (*Server).toolPlan,
	"cachepal_explain":     (*Server).toolExplain,
	"cachepal_clean":       (*Server).toolClean,
	"cachepal_rules":       (*Server).toolRules,
	"cachepal_history":     (*Server).toolHistory,
	"cachepal_projects":    (*Server).toolProjects,
	"cachepal_attribution": (*Server).toolAttribution,
}

func toolDefs() []toolDef {
	return []toolDef{
		{
			Name:  "cachepal_scan",
			Title: "Scan reclaimable cache",
			Description: "Read-only scan of AI-tool and developer caches. Returns every candidate with its size, " +
				"risk level, regeneration cost and why it exists. Never deletes anything.",
			Annotations: map[string]any{"readOnlyHint": true, "idempotentHint": true},
			InputSchema: objectSchema(map[string]any{
				"scope": arraySchema("string", "Directories or drive roots to scan. Omit to use the user's configured scan roots; empty means whole disk."),
				"minMB": numberSchema("Only report candidates at least this large, in MB."),
				"limit": intSchema("Maximum candidates to return, largest first. Default 40, max 200."),
			}),
		},
		{
			Name:  "cachepal_plan",
			Title: "Build a cleanup plan",
			Description: "Read-only. Turns scan results into an ordered plan with a safety verdict per item, and " +
				"issues a planToken. cachepal_clean requires that token for any item that is not risk \"safe\".",
			Annotations: map[string]any{"readOnlyHint": true, "idempotentHint": true},
			InputSchema: objectSchema(map[string]any{
				"scope":  arraySchema("string", "Directories or drive roots to scan. Omit to use configured roots."),
				"goalGB": numberSchema("Target free space in GB. When set, the plan selects largest-first until the goal is met."),
				"risks":  arraySchema("string", `Risk levels to include. Default ["safe"]. Allowed: safe, confirm, regret, sensitive.`),
				"limit":  intSchema("Maximum plan items. Default 40, max 200."),
			}),
		},
		{
			Name:  "cachepal_explain",
			Title: "Explain a rule",
			Description: "Read-only. Explains why a specific rule is safe or risky: what the data is, whether it " +
				"regenerates, rebuild cost, login-state impact, and the official command when path deletion is forbidden.",
			Annotations: map[string]any{"readOnlyHint": true, "idempotentHint": true},
			InputSchema: objectSchema(map[string]any{
				"ruleId": stringSchema("Rule id exactly as returned by cachepal_scan or cachepal_plan."),
			}, "ruleId"),
		},
		{
			Name:  "cachepal_clean",
			Title: "Clean selected rules",
			Description: "The only tool that deletes. Moves items to the OS trash (undoable). Requires confirm=true, the " +
				"planToken from cachepal_plan, and the user to have enabled MCP delete permission in CachePal's " +
				"\"AI access\" panel (otherwise the tool refuses; there is no way to enable it from here). sensitive and " +
				"measure_only items are always refused and must be handed back to the user. The token is rejected if " +
				"the on-disk state changed since planning.",
			Annotations: map[string]any{"readOnlyHint": false, "destructiveHint": true, "idempotentHint": false},
			InputSchema: objectSchema(map[string]any{
				"ruleIds":        arraySchema("string", "Rule ids to clean. Must come from cachepal_scan or cachepal_plan."),
				"confirm":        boolSchema("Must be true to actually delete. When false or omitted the call is a dry run."),
				"planToken":      stringSchema("Token from cachepal_plan. Required for every clean call, including risk \"safe\"."),
				"confirmMeasure": boolSchema("Explicit second confirmation for measure_only items (model weights, shared blobs)."),
				"scope":          arraySchema("string", "Directories or drive roots to scan before cleaning. Omit to use configured roots."),
			}, "ruleIds"),
		},
		{
			Name:  "cachepal_rules",
			Title: "List rule catalog",
			Description: "Read-only. Lists every built-in rule with risk, kind, category and impact. Set lint=true to " +
				"run a static health check instead: which rules still have a target on this machine, and which ones " +
				"look rotted (tool directory exists but the cache path is gone). Set stats=true for local per-rule " +
				"hit rates accumulated from GUI scans; this never triggers a scan or sends data anywhere.",
			Annotations: map[string]any{"readOnlyHint": true, "idempotentHint": true},
			InputSchema: objectSchema(map[string]any{
				"risk":  stringSchema("Filter by risk level, e.g. safe."),
				"query": stringSchema("Case-insensitive substring match on rule id, name or category."),
				"lint":  boolSchema("Return the static health check (path existence, structural issues) instead of the catalog."),
				"stats": boolSchema("Return local per-rule hit rates (scans, hits, hitRate, bytes, lastHitAt) instead of the catalog."),
			}),
		},
		{
			Name:  "cachepal_projects",
			Title: "Project caches with git state",
			Description: "Read-only. Groups build caches (node_modules, target, .next, .turbo...) by project instead of " +
				"by rule, and attaches git state: uncommitted tracked files, unpushed commits, idle days, and a verdict " +
				"(clean | review | blocked). Use it to answer which repositories are safe to purge right now.",
			Annotations: map[string]any{"readOnlyHint": true, "idempotentHint": true},
			InputSchema: objectSchema(map[string]any{
				"roots": arraySchema("string", "Project search roots. Omit to use the discover_roots declared by the built-in rules."),
				"minMB": numberSchema("Only include projects whose caches total at least this size. Default 50."),
			}),
		},
		{
			Name:  "cachepal_attribution",
			Title: "Disk space attribution",
			Description: "Read-only. Reconciles total disk usage against what CachePal can explain: reclaimable, locked " +
				"(protected / measure-only) and unattributed. Use it when the user asks where their disk space went, or " +
				"why cleaning did not free as much as expected.",
			Annotations: map[string]any{"readOnlyHint": true, "idempotentHint": true},
			InputSchema: objectSchema(map[string]any{
				"scope": arraySchema("string", "Directories or drive roots to scan. Omit to use configured roots."),
			}),
		},
		{
			Name:  "cachepal_history",
			Title: "Scan and cleanup history",
			Description: "Read-only. Recent scan summaries plus cleanup tasks that were interrupted and can still be " +
				"undone with `cachepal undo <taskId>`.",
			Annotations: map[string]any{"readOnlyHint": true, "idempotentHint": true},
			InputSchema: objectSchema(nil),
		},
	}
}

// ---------- 通用 schema 辅助 ----------

func objectSchema(props map[string]any, required ...string) map[string]any {
	if props == nil {
		props = map[string]any{}
	}
	s := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func arraySchema(itemType, desc string) map[string]any {
	return map[string]any{"type": "array", "items": map[string]any{"type": itemType}, "description": desc}
}

func stringSchema(desc string) map[string]any {
	return map[string]any{"type": "string", "description": desc}
}

func numberSchema(desc string) map[string]any {
	return map[string]any{"type": "number", "description": desc}
}

func intSchema(desc string) map[string]any {
	return map[string]any{"type": "integer", "description": desc}
}

func boolSchema(desc string) map[string]any {
	return map[string]any{"type": "boolean", "description": desc}
}

// ---------- scan ----------

type candidateView struct {
	RuleID        string   `json:"ruleId"`
	Name          string   `json:"name"`
	Risk          string   `json:"risk"`
	Kind          string   `json:"kind"`
	Category      string   `json:"category,omitempty"`
	Vendor        string   `json:"vendor,omitempty"`
	SizeBytes     int64    `json:"sizeBytes"`
	ItemCount     int      `json:"itemCount"`
	Regenerable   bool     `json:"regenerable"`
	Impact        string   `json:"impact,omitempty"`
	ImpactWarning string   `json:"impactWarning,omitempty"`
	Selectable    bool     `json:"selectable"`
	Selected      bool     `json:"selected"`
	PathCount     int      `json:"pathCount"`
	Paths         []string `json:"paths"`
}

// maxPathsPerCandidate 限制返回的路径条数：agent 通常只需要判断位置，
// 完整路径表会撑爆上下文，也会暴露不必要的目录结构。
const maxPathsPerCandidate = 3

func viewCandidate(c scan.Candidate) candidateView {
	paths := c.Paths
	truncated := false
	if len(paths) > maxPathsPerCandidate {
		paths = paths[:maxPathsPerCandidate]
		truncated = true
	}
	_ = truncated
	return candidateView{
		RuleID:        c.RuleID,
		Name:          c.Name,
		Risk:          string(c.Risk),
		Kind:          string(c.Kind),
		Category:      c.Category,
		Vendor:        c.Vendor,
		SizeBytes:     c.SizeBytes,
		ItemCount:     c.ItemCount,
		Regenerable:   c.Regenerable,
		Impact:        c.Impact,
		ImpactWarning: c.ImpactWarning,
		Selectable:    c.Selectable(),
		Selected:      c.Selected,
		PathCount:     len(c.Paths),
		Paths:         paths,
	}
}

type riskAgg struct {
	Count int   `json:"count"`
	Bytes int64 `json:"bytes"`
}

type scanOut struct {
	ScannedAt          string             `json:"scannedAt"`
	Scope              []string           `json:"scope"`
	ScopeNote          string             `json:"scopeNote,omitempty"`
	TotalAllBytes      int64              `json:"totalAllBytes"`
	TotalSelectedBytes int64              `json:"totalSelectedBytes"`
	CandidateCount     int                `json:"candidateCount"`
	Returned           int                `json:"returned"`
	Truncated          bool               `json:"truncated"`
	ByRisk             map[string]riskAgg `json:"byRisk"`
	Candidates         []candidateView    `json:"candidates"`
	Skipped            map[string]int     `json:"skipped,omitempty"`
	Hint               string             `json:"hint,omitempty"`
}

func (s *Server) runScan(ctx context.Context, roots []string, minMB int) (*scan.Plan, []string) {
	if len(roots) == 0 {
		roots = state.LoadSettings().ScanRoots
	}
	sc := scan.New(s.eng.Reg, s.eng.Policy, s.eng.Home).WithScope(roots)
	if minMB > 0 {
		sc = sc.WithSizeRange(minMB, 0)
	}
	plan, err := sc.Scan(ctx)
	if err != nil {
		return nil, roots
	}
	return plan, roots
}

func (s *Server) toolScan(ctx context.Context, args json.RawMessage) (any, error) {
	var in struct {
		Scope []string `json:"scope"`
		MinMB float64  `json:"minMB"`
		Limit int      `json:"limit"`
	}
	if err := decodeArgs(args, &in); err != nil {
		return nil, err
	}
	limit := clamp(in.Limit, 40, 1, 200)
	plan, roots := s.runScan(ctx, in.Scope, int(in.MinMB))
	if plan == nil {
		return nil, errors.New("scan failed; see server stderr")
	}

	cands := append([]scan.Candidate(nil), plan.Candidates...)
	sort.SliceStable(cands, func(i, j int) bool { return cands[i].SizeBytes > cands[j].SizeBytes })

	out := scanOut{
		ScannedAt:          time.Now().UTC().Format(time.RFC3339),
		Scope:              roots,
		TotalSelectedBytes: plan.TotalBytes,
		CandidateCount:     len(cands),
		ByRisk:             map[string]riskAgg{},
		Skipped:            plan.SkipCounts,
	}
	if len(roots) == 0 {
		out.ScopeNote = "no scope configured; whole disk was scanned"
	}
	for _, c := range cands {
		out.TotalAllBytes += c.SizeBytes
		agg := out.ByRisk[string(c.Risk)]
		agg.Count++
		agg.Bytes += c.SizeBytes
		out.ByRisk[string(c.Risk)] = agg
	}
	if len(cands) > limit {
		out.Truncated = true
		cands = cands[:limit]
	}
	out.Returned = len(cands)
	out.Candidates = make([]candidateView, 0, len(cands))
	for _, c := range cands {
		out.Candidates = append(out.Candidates, viewCandidate(c))
	}
	if out.TotalAllBytes == 0 {
		out.Hint = "nothing reclaimable was found; the disk may already be clean, or the scope excludes the caches"
	} else {
		out.Hint = "call cachepal_plan to get a planToken before cleaning anything that is not risk \"safe\""
	}
	return out, nil
}

// ---------- plan ----------

type planItem struct {
	RuleID      string   `json:"ruleId"`
	Name        string   `json:"name"`
	Risk        string   `json:"risk"`
	Verdict     string   `json:"verdict"`
	SizeBytes   int64    `json:"sizeBytes"`
	ItemCount   int      `json:"itemCount"`
	Regenerable bool     `json:"regenerable"`
	Paths       []string `json:"paths,omitempty"`
	Reason      string   `json:"reason,omitempty"`
}

type planOut struct {
	ScannedAt     string     `json:"scannedAt"`
	Scope         []string   `json:"scope"`
	PlanToken     string     `json:"planToken,omitempty"`
	ExpiresInSec  int        `json:"expiresInSeconds,omitempty"`
	GoalGB        float64    `json:"goalGB,omitempty"`
	GoalMet       bool       `json:"goalMet"`
	SelectedBytes int64      `json:"selectedBytes"`
	SelectedCount int        `json:"selectedCount"`
	Items         []planItem `json:"items"`
	Excluded      []planItem `json:"excluded,omitempty"`
	NextStep      string     `json:"nextStep"`
}

// verdictFor 把风险等级翻译成 agent 能直接照做的动作。
// 这里是「判断依据」的对外表达：不是让模型自己猜 safe 是什么意思。
func verdictFor(r rule.Risk) (verdict, reason string) {
	switch r {
	case rule.RiskSafe:
		return "clean", "pure cache; regenerates automatically on next use"
	case rule.RiskConfirm:
		return "needsReview", "deleting removes logs/temp data that will not come back by itself"
	case rule.RiskRegret:
		return "needsReview", "deleting loses state the user may want; recovery is expensive"
	case rule.RiskSensitive:
		return "needsReview", "session history, local models or VM images; deletion is irreversible in practice"
	case rule.RiskMeasureOnly:
		return "blocked", "model weights or shared blobs; requires explicit second confirmation and may break indexes"
	case rule.RiskProtected:
		return "blocked", "credentials, config or the tool itself; never deletable by path"
	default:
		return "blocked", "unclassified location; CachePal refuses to delete what it cannot explain"
	}
}

func (s *Server) toolPlan(ctx context.Context, args json.RawMessage) (any, error) {
	var in struct {
		Scope  []string `json:"scope"`
		GoalGB float64  `json:"goalGB"`
		Risks  []string `json:"risks"`
		Limit  int      `json:"limit"`
	}
	if err := decodeArgs(args, &in); err != nil {
		return nil, err
	}
	limit := clamp(in.Limit, 40, 1, 200)
	allowed := map[rule.Risk]bool{rule.RiskSafe: true}
	if len(in.Risks) > 0 {
		allowed = map[rule.Risk]bool{}
		for _, r := range in.Risks {
			switch rule.Risk(strings.TrimSpace(r)) {
			case rule.RiskSafe, rule.RiskConfirm, rule.RiskRegret, rule.RiskSensitive, rule.RiskMeasureOnly:
				allowed[rule.Risk(strings.TrimSpace(r))] = true
			default:
				return nil, fmt.Errorf("unknown risk %q; allowed: safe, confirm, regret, sensitive, measure_only", r)
			}
		}
	}

	plan, roots := s.runScan(ctx, in.Scope, 0)
	if plan == nil {
		return nil, errors.New("scan failed; see server stderr")
	}
	cands := append([]scan.Candidate(nil), plan.Candidates...)
	sort.SliceStable(cands, func(i, j int) bool { return cands[i].SizeBytes > cands[j].SizeBytes })

	goalBytes := int64(in.GoalGB * (1 << 30))
	out := planOut{
		ScannedAt: time.Now().UTC().Format(time.RFC3339),
		Scope:     roots,
		GoalGB:    in.GoalGB,
		Items:     []planItem{},
	}
	var picked []planItem
	for _, c := range cands {
		verdict, reason := verdictFor(c.Risk)
		item := planItem{
			RuleID: c.RuleID, Name: c.Name, Risk: string(c.Risk), Verdict: verdict,
			SizeBytes: c.SizeBytes, ItemCount: c.ItemCount, Regenerable: c.Regenerable, Reason: reason,
			Paths: append([]string(nil), c.ExecutionPaths()...),
		}
		if !allowed[c.Risk] || !c.Selectable() {
			out.Excluded = append(out.Excluded, item)
			continue
		}
		if goalBytes > 0 && out.SelectedBytes >= goalBytes {
			out.Excluded = append(out.Excluded, item)
			continue
		}
		if len(picked) >= limit {
			out.Excluded = append(out.Excluded, item)
			continue
		}
		picked = append(picked, item)
		out.SelectedBytes += c.SizeBytes
	}
	out.Items = picked
	out.SelectedCount = len(picked)
	out.GoalMet = goalBytes == 0 || out.SelectedBytes >= goalBytes

	if len(picked) > 0 {
		rec := make([]planItem, 0, len(picked))
		rec = append(rec, picked...)
		token, ttl := s.plans.issue(rec)
		out.PlanToken = token
		out.ExpiresInSec = int(ttl.Seconds())
		out.NextStep = "call cachepal_clean with confirm=true and these ruleIds" +
			nonSafeSuffix(picked) + "; the planToken is required for non-safe items and expires"
	} else {
		out.NextStep = "nothing matched; widen scope, raise limit, or pass risks to include reviewable items"
	}
	return out, nil
}

func nonSafeSuffix(items []planItem) string {
	for _, it := range items {
		if it.Risk != string(rule.RiskSafe) {
			return " (planToken required: at least one item is not risk \"safe\")"
		}
	}
	return ""
}

// ---------- explain ----------

type explainOut struct {
	RuleID          string   `json:"ruleId"`
	Name            string   `json:"name"`
	Risk            string   `json:"risk"`
	RiskMeaning     string   `json:"riskMeaning"`
	Kind            string   `json:"kind"`
	Category        string   `json:"category"`
	Regenerable     bool     `json:"regenerable"`
	Impact          string   `json:"impact,omitempty"`
	ImpactWarning   string   `json:"impactWarning,omitempty"`
	RebuildCost     string   `json:"rebuildCost,omitempty"`
	RebuildCostNote string   `json:"rebuildCostNote,omitempty"`
	RequiresNetwork bool     `json:"requiresNetwork"`
	Shared          bool     `json:"shared"`
	AffectsLogin    bool     `json:"affectsLoginState"`
	PostCleanHint   string   `json:"postCleanHint,omitempty"`
	Paths           []string `json:"pathPatterns,omitempty"`
	Command         []string `json:"command,omitempty"`
	Guide           []string `json:"guide,omitempty"`
	NoPathDelete    bool     `json:"noPathDelete"`
	Verdict         string   `json:"verdict"`
	VerdictReason   string   `json:"verdictReason"`
}

// riskMeaning 是给模型看的风险语义，避免它把 "confirm" 误解成 "安全".
func riskMeaning(r rule.Risk) string {
	switch r {
	case rule.RiskSafe:
		return "safe: pure cache, regenerates automatically, default-selected"
	case rule.RiskConfirm:
		return "confirm: offered but not pre-selected; deletion is not automatically recoverable in effect"
	case rule.RiskRegret:
		return "regret: deleting loses state that is expensive or impossible to rebuild"
	case rule.RiskSensitive:
		return "sensitive: private data (history, models, VM images); offered only after explicit review"
	case rule.RiskMeasureOnly:
		return "measure_only: measured for transparency only; path deletion needs a second confirmation"
	case rule.RiskProtected:
		return "protected: credentials, config or the tool itself; structurally locked, never deletable"
	default:
		return "unknown: not matched by any rule; listed with size only, never deletable"
	}
}

func (s *Server) toolExplain(ctx context.Context, args json.RawMessage) (any, error) {
	var in struct {
		RuleID string `json:"ruleId"`
	}
	if err := decodeArgs(args, &in); err != nil {
		return nil, err
	}
	id := strings.TrimSpace(in.RuleID)
	if id == "" {
		return nil, errors.New("ruleId is required")
	}
	var found *rule.Rule
	for i := range s.eng.Reg.Rules {
		if s.eng.Reg.Rules[i].ID == id {
			found = &s.eng.Reg.Rules[i]
			break
		}
	}
	if found == nil {
		return nil, fmt.Errorf("unknown rule %q; call cachepal_rules or cachepal_scan for valid ids", id)
	}
	verdict, reason := verdictFor(found.Risk)
	return explainOut{
		RuleID:          found.ID,
		Name:            found.Name,
		Risk:            string(found.Risk),
		RiskMeaning:     riskMeaning(found.Risk),
		Kind:            string(found.EffectiveKind()),
		Category:        found.EffectiveCategory(),
		Regenerable:     found.Regenerable,
		Impact:          found.Impact,
		ImpactWarning:   found.ImpactWarning,
		RebuildCost:     found.RebuildCost,
		RebuildCostNote: found.RebuildCostNote,
		RequiresNetwork: found.RequiresNetwork,
		Shared:          found.Shared,
		AffectsLogin:    found.AffectsLoginState,
		PostCleanHint:   found.PostCleanHint,
		Paths:           found.Paths,
		Command:         found.Command,
		Guide:           found.Guide,
		NoPathDelete:    found.NoPathDelete,
		Verdict:         verdict,
		VerdictReason:   reason,
	}, nil
}

// ---------- clean ----------

type cleanItemOut struct {
	RuleID     string       `json:"ruleId"`
	Action     string       `json:"action"`
	FreedBytes int64        `json:"freedBytes"`
	Paths      []string     `json:"paths,omitempty"`
	Skipped    []clean.Skip `json:"skipped,omitempty"`
	Error      string       `json:"error,omitempty"`
}

type cleanOut struct {
	DryRun     bool           `json:"dryRun"`
	Scope      []string       `json:"scope,omitempty"`
	RuleIDs    []string       `json:"ruleIds"`
	Missing    []string       `json:"missing,omitempty"`
	TotalBytes int64          `json:"totalBytes"`
	Reclaimed  int64          `json:"reclaimed"`
	Items      []cleanItemOut `json:"items"`
	UndoHint   string         `json:"undoHint,omitempty"`
	Note       string         `json:"note,omitempty"`
}

func (s *Server) toolClean(ctx context.Context, args json.RawMessage) (any, error) {
	var in struct {
		RuleIDs        []string `json:"ruleIds"`
		Confirm        bool     `json:"confirm"`
		PlanToken      string   `json:"planToken"`
		ConfirmMeasure bool     `json:"confirmMeasure"`
		Scope          []string `json:"scope"`
	}
	if err := decodeArgs(args, &in); err != nil {
		return nil, err
	}
	if len(in.RuleIDs) == 0 {
		return nil, errors.New("ruleIds is required; use ids returned by cachepal_scan or cachepal_plan")
	}
	if len(in.RuleIDs) > maxCleanRules {
		return nil, fmt.Errorf("too many rules in one call (%d > %d); split the work", len(in.RuleIDs), maxCleanRules)
	}

	plan, roots := s.runScan(ctx, in.Scope, 0)
	if plan == nil {
		return nil, errors.New("scan failed; see server stderr")
	}
	want := map[string]bool{}
	for _, id := range in.RuleIDs {
		want[strings.TrimSpace(id)] = true
	}
	var picked []scan.Candidate
	current := map[string]int64{}
	unknown := make([]string, 0)
	for _, c := range plan.Candidates {
		if !want[c.RuleID] {
			continue
		}
		picked = append(picked, c)
		current[c.RuleID] = c.SizeBytes
		delete(want, c.RuleID)
	}
	for id := range want {
		unknown = append(unknown, id)
	}
	sort.Strings(unknown)
	if len(picked) == 0 {
		return nil, fmt.Errorf("no candidate matched the given rule ids on this scan; unknown or not present: %s",
			strings.Join(unknown, ", "))
	}

	// 所有真实删除都要过两道独立闸门：
	//   1. 用户授权（GUI 写入的 grant），agent 无法自行获得；
	//   2. plan token，证明「先计划、再删除」且计划后磁盘状态未变。
	// dry-run 不删除任何东西，因此不要求 token——预览应该是零成本的。
	if in.Confirm {
		allow, ok, reason := s.auth.current()
		if !ok {
			return nil, errors.New(reason)
		}
		if err := s.cleanGate(picked, in.PlanToken, current, allow); err != nil {
			return nil, err
		}
	}

	out := cleanOut{DryRun: !in.Confirm, Scope: roots, RuleIDs: in.RuleIDs, Missing: unknown}
	for _, c := range picked {
		out.TotalBytes += c.SizeBytes
	}
	if !in.Confirm {
		for _, c := range picked {
			out.Items = append(out.Items, cleanItemOut{
				RuleID: c.RuleID, Action: string(clean.ActionTrash), FreedBytes: c.SizeBytes, Paths: c.Paths,
			})
		}
		out.Note = "dry run: nothing was deleted; pass confirm=true to move these items to the OS trash"
		return out, nil
	}

	for i := range picked {
		picked[i].ConfirmedMeasureOnly = in.ConfirmMeasure
	}
	results := s.eng.Executor.Execute(ctx, picked, false, clean.MethodTrash)
	anyFailed := false
	for _, r := range results {
		item := cleanItemOut{
			RuleID: r.RuleID, Action: string(r.Action), FreedBytes: r.FreedBytes,
			Paths: r.Paths, Skipped: r.Skipped,
		}
		if r.Err != nil {
			anyFailed = true
			item.Error = r.Err.Error()
		}
		for _, m := range r.Moved {
			out.Reclaimed += m.Size
		}
		out.Items = append(out.Items, item)
	}
	if !anyFailed {
		s.plans.consume(in.PlanToken)
	}
	out.UndoHint = "items were moved to the OS trash; the user can restore them from Trash or CachePal's history"
	if out.Reclaimed == 0 {
		out.Note = "nothing was moved; check per-item errors (running agent, permission, identity drift, trash unavailable)"
	}
	return out, nil
}

// cleanGate 判断一次 clean 请求是否被允许。
//
// 它不重复 core 的安全判断（risk / policy / identity 仍在执行器里硬性生效），
// 只回答 MCP 特有的问题：用户是否授权了这条规则，且调用方是否真的先做过
// 计划、计划是否仍然成立。单独抽出来是为了能被直接测试——这是「agent 不能
// 凭记忆、也不能绕过用户删除」的唯一凭据。
//
// 三道判定，任意一道失败都拒绝整次调用：
//  1. 每一条被选中的规则都必须在用户授权范围内（sensitive / measure_only
//     永远不在范围内，需要 GUI 的二次确认）。
//  2. planToken 必填——包括全部为 risk "safe" 的调用。
//  3. token 与当前磁盘状态一致，且授权的路径集合完全包含本次要删的路径。
func (s *Server) cleanGate(picked []scan.Candidate, token string, current map[string]int64, allow grantAllowance) error {
	if len(picked) == 0 {
		return errors.New("nothing selected")
	}
	var total int64
	for _, c := range picked {
		total += c.SizeBytes
		if err := allow.allows(c.RuleID, string(c.Risk), total); err != nil {
			return err
		}
	}
	if token == "" {
		return errors.New("planToken required: call cachepal_plan first and pass the token it returns")
	}
	rec, ok := s.plans.lookup(token)
	if !ok {
		return errors.New("planToken is unknown or expired; call cachepal_plan again")
	}
	if stale := rec.stale(current); len(stale) > 0 {
		return fmt.Errorf("stateChanged: %s changed since the plan was made; call cachepal_plan again",
			strings.Join(stale, ", "))
	}
	for _, c := range picked {
		// token 必须覆盖候选的**全部**执行路径，而不只是第一条：候选可能在
		// 计划后被追加路径（或在多路径规则里部分变化）。
		for _, p := range c.ExecutionPaths() {
			if !rec.allows(c.RuleID, p) {
				return fmt.Errorf("planToken does not authorize %s (%s); call cachepal_plan again", c.RuleID, p)
			}
		}
	}
	return nil
}

// ---------- rules ----------

type ruleView struct {
	RuleID      string `json:"ruleId"`
	Name        string `json:"name"`
	Risk        string `json:"risk"`
	Kind        string `json:"kind"`
	Category    string `json:"category"`
	Regenerable bool   `json:"regenerable"`
	Impact      string `json:"impact,omitempty"`
}

type rulesOut struct {
	Total  int            `json:"total"`
	Counts map[string]int `json:"countsByRisk"`
	Rules  []ruleView     `json:"rules"`
}

func (s *Server) toolRules(ctx context.Context, args json.RawMessage) (any, error) {
	var in struct {
		Risk  string `json:"risk"`
		Query string `json:"query"`
		Lint  bool   `json:"lint"`
		Stats bool   `json:"stats"`
	}
	if err := decodeArgs(args, &in); err != nil {
		return nil, err
	}
	if in.Lint {
		return rulelint.Run(s.eng.Reg, s.eng.Home, runtime.GOOS), nil
	}
	if in.Stats {
		return rulestats.Load(), nil
	}
	risk := strings.ToLower(strings.TrimSpace(in.Risk))
	q := strings.ToLower(strings.TrimSpace(in.Query))
	out := rulesOut{Counts: map[string]int{}, Rules: []ruleView{}}
	for _, r := range s.eng.Reg.Rules {
		out.Counts[string(r.Risk)]++
		if risk != "" && string(r.Risk) != risk {
			continue
		}
		if q != "" {
			hay := strings.ToLower(r.ID + " " + r.Name + " " + r.EffectiveCategory())
			if !strings.Contains(hay, q) {
				continue
			}
		}
		out.Rules = append(out.Rules, ruleView{
			RuleID: r.ID, Name: r.Name, Risk: string(r.Risk), Kind: string(r.EffectiveKind()),
			Category: r.EffectiveCategory(), Regenerable: r.Regenerable, Impact: r.Impact,
		})
	}
	sort.Slice(out.Rules, func(i, j int) bool { return out.Rules[i].RuleID < out.Rules[j].RuleID })
	out.Total = len(out.Rules)
	return out, nil
}

// ---------- projects ----------

func (s *Server) toolProjects(ctx context.Context, args json.RawMessage) (any, error) {
	var in struct {
		Roots []string `json:"roots"`
		MinMB float64  `json:"minMB"`
	}
	if err := decodeArgs(args, &in); err != nil {
		return nil, err
	}
	rep := projects.Discover(ctx, s.eng.Reg, in.Roots, int(in.MinMB))
	if len(rep.Projects) == 0 {
		return rep, nil
	}
	// 上下文预算：每个项目最多带 6 个缓存目录，按体量降序已经排好。
	for i := range rep.Projects {
		if len(rep.Projects[i].Caches) > 6 {
			rep.Projects[i].Caches = rep.Projects[i].Caches[:6]
		}
	}
	return rep, nil
}

// ---------- attribution ----------

func (s *Server) toolAttribution(ctx context.Context, args json.RawMessage) (any, error) {
	var in struct {
		Scope []string `json:"scope"`
	}
	if err := decodeArgs(args, &in); err != nil {
		return nil, err
	}
	plan, roots := s.runScan(ctx, in.Scope, 0)
	if plan == nil {
		return nil, errors.New("scan failed; see server stderr")
	}
	probe := s.eng.Home
	for _, r := range roots {
		if _, err := os.Stat(r); err == nil {
			probe = r
			break
		}
	}
	vol, ok := space.Read(probe)
	return attribution.Build(vol, ok, plan.Candidates), nil
}

// ---------- history ----------

type historyScan struct {
	StartedAt        string `json:"startedAt"`
	DurationMs       int64  `json:"durationMs"`
	SourceCount      int    `json:"sourceCount"`
	ItemCount        int    `json:"itemCount"`
	ReclaimableBytes int64  `json:"reclaimableBytes"`
}

type historyPending struct {
	TaskID         string `json:"taskId"`
	StartedAt      string `json:"startedAt"`
	Method         string `json:"method"`
	MovedCount     int    `json:"movedCount"`
	UncertainCount int    `json:"uncertainCount"`
	TotalCount     int    `json:"totalCount"`
}

type historyOut struct {
	Scans   []historyScan    `json:"scans"`
	Pending []historyPending `json:"pending"`
	Note    string           `json:"note,omitempty"`
}

func (s *Server) toolHistory(ctx context.Context, args json.RawMessage) (any, error) {
	out := historyOut{Scans: []historyScan{}, Pending: []historyPending{}}
	for _, r := range state.LoadScanHistory() {
		out.Scans = append(out.Scans, historyScan{
			StartedAt: r.StartedAt, DurationMs: r.DurationMs, SourceCount: r.SourceCount,
			ItemCount: r.ItemCount, ReclaimableBytes: r.ReclaimableBytes,
		})
	}
	for _, j := range state.PendingJournals() {
		out.Pending = append(out.Pending, historyPending{
			TaskID: j.TaskID, StartedAt: j.StartedAt, Method: j.Method,
			MovedCount: len(j.MovedEntries()), UncertainCount: j.UncertainEntries(), TotalCount: len(j.Entries),
		})
	}
	if len(out.Pending) > 0 {
		out.Note = "pending tasks were interrupted mid-clean; they can be undone from the terminal with `cachepal undo <taskId>`"
	}
	return out, nil
}

// ---------- 小工具 ----------

func decodeArgs(raw json.RawMessage, dst any) error {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return fmt.Errorf("invalid arguments: %w", err)
	}
	return nil
}

func clamp(v, def, min, max int) int {
	if v == 0 {
		return def
	}
	if v < min {
		return min
	}
	if v > max {
		return max
	}
	return v
}
