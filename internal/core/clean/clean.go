// Package clean executes cleanup candidates produced by scan. Every operation
// is guarded by the safety policy, and the executor supports a dry-run mode
// that reports what WOULD happen without touching the filesystem.
//
// In this round only dry-run is wired to the executor; real file deletion and
// command invocation land in a later step behind the same interface, so adding
// them does not change callers.
package clean

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/HanoCode/CachePal/internal/core/identity"
	"github.com/HanoCode/CachePal/internal/core/safety"
	"github.com/HanoCode/CachePal/internal/core/scan"
	"github.com/HanoCode/CachePal/internal/core/trash"
)

// Action is the kind of operation to perform on a candidate.
type Action string

const (
	ActionDelete  Action = "delete"  // remove files/dirs
	ActionTrash   Action = "trash"   // move to platform trash (recoverable)
	ActionCommand Action = "command" // run a rule's official cleanup command
)

// Result describes the outcome of cleaning one candidate.
type Result struct {
	RuleID     string   `json:"ruleId"`
	Action     Action   `json:"action"`
	DryRun     bool     `json:"dryRun"`
	Paths      []string `json:"paths"`
	FreedBytes int64    `json:"freedBytes"`
	// Moved records what the trash backend actually moved, for the undo ledger.
	Moved []trash.Entry `json:"moved,omitempty"`
	// Skipped lists paths the executor refused, with reasons (identity drift,
	// trash unavailable, partial move failure).
	Skipped []Skip `json:"skipped,omitempty"`
	// Err is non-nil if the candidate could not be cleaned.
	Err error `json:"-"`
}

// Skip is a path the executor refused to move, with the reason.
type Skip struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// Executor performs cleanup. It is intentionally narrow so a future
// privileged (elevated-helper) implementation can satisfy it without
// changing callers.
type Executor interface {
	// Execute cleans the given candidates. When dry is true it only
	// reports what would happen. method chooses the deletion strategy
	// (MethodTrash keeps items recoverable; MethodPermanent removes them).
	// ctx allows cancellation and is passed to any rule-level hooks.
	Execute(ctx context.Context, candidates []scan.Candidate, dry bool, method Method) []Result
	// Undo restores the items a previous Execute moved to trash.
	Undo(results []Result) *UndoReport
}

// Method 选择删除策略。默认 MethodTrash（可恢复）。
type Method string

const (
	// MethodTrash 移入回收站，可撤销。
	MethodTrash Method = "trash"
	// MethodPermanent 永久删除。只在调用方显式传入时生效；
	// 永久删除不再经过回收站闸门，但其余闸门（风险/安全/TOCTOU）不变。
	MethodPermanent Method = "permanent"
)

// localExecutor runs cleanup in-process with normal user permissions.
type localExecutor struct {
	policy *safety.Policy
	bin    trash.Trash
	vetoer Vetoer
}

// NewLocal returns an Executor that operates in this process, moving items to
// the platform trash backend bin.
func NewLocal(policy *safety.Policy, bin trash.Trash) Executor {
	return &localExecutor{policy: policy, bin: bin}
}

// Vetoer 判断某条清理规则当前是否允许执行，例如其归属的 agent 正在运行。
// 返回非 nil 即跳过该候选项，错误信息可直接展示给用户。
// 实现方必须 fail-closed：无法确认时应返回错误而不是放行。
type Vetoer interface {
	Veto(ctx context.Context, ruleID string) error
}

// NewLocalWithVetoer 与 NewLocal 相同，但在执行前额外咨询 vetoer。
// vetoer 为 nil 时等价于 NewLocal。
func NewLocalWithVetoer(policy *safety.Policy, bin trash.Trash, vetoer Vetoer) Executor {
	return &localExecutor{policy: policy, bin: bin, vetoer: vetoer}
}

// Execute implements Executor. It performs a two-phase delete with a TOCTOU
// re-check: before any path is moved it re-verifies the identity captured at
// scan time, aborting only drifted paths.
//
// Execution order per candidate:
//  1. Safety gate (policy.CheckAll) — non-negotiable, always first.
//  2. Hook PreCheck — may veto cleanup for rule-specific reasons.
//  3. Dry-run short-circuit (if dry).
//  4. Trash-availability gate — refuse rather than hard-delete.
//  5. Identity re-check per path (TOCTOU) — abort only drifted paths.
//  6. Move survivors to trash.
//  7. Hook PostRun — follow-up after a successful cleanup.
func (e *localExecutor) Execute(ctx context.Context, candidates []scan.Candidate, dry bool, method Method) []Result {
	results := make([]Result, 0, len(candidates))
	for _, c := range candidates {
		res := Result{
			RuleID:     c.RuleID,
			Paths:      c.Paths,
			FreedBytes: c.SizeBytes,
		}

		// 0. 风险闸门：不可选风险（protected / unknown）无论调用方传入什么，
		// 都在结构上被拒绝。
		if !c.Selectable() {
			res.Err = fmt.Errorf("risk %q is not selectable; refusing to clean %s", c.Risk, c.RuleID)
			results = append(results, res)
			continue
		}
		// 0a. 系统级禁删位置：即使 measure_only 已二次确认，也绝不按路径删除，
		// 只通过 Guide 引导官方命令（DESIGN.md §10.5）。
		if c.NoPathDelete {
			res.Err = fmt.Errorf("path deletion forbidden for system-critical location %s; use the official command", c.RuleID)
			results = append(results, res)
			continue
		}
		// 0b. measure_only 二次确认闸门：模型权重/共享 blob 删除可能破坏索引，
		// 必须显式置位 ConfirmedMeasureOnly（UI 专属弹窗 / CLI --confirm-measure）。
		// 这是核心层硬闸门，任何调用路径都无法绕过。
		if c.Risk.NeedsSecondConfirm() && !c.ConfirmedMeasureOnly {
			res.Err = fmt.Errorf("risk %q needs explicit second confirmation; refusing to clean %s", c.Risk, c.RuleID)
			results = append(results, res)
			continue
		}

		// 1. Safety gate: runs before hooks so no hook can bypass it.
		if err := e.policy.CheckAll(c.Paths); err != nil {
			res.Err = err
			results = append(results, res)
			continue
		}

		// 2. Agent veto: 归属 agent 正在运行时拒绝清理。dry-run 也走此闸门，
		// 使预览与真实执行结论一致。
		if e.vetoer != nil {
			if err := e.vetoer.Veto(ctx, c.RuleID); err != nil {
				res.Err = err
				results = append(results, res)
				continue
			}
		}

		// 3. Hook PreCheck: may veto cleanup; cannot modify paths or override
		// safety.
		if err := preCheckCandidate(ctx, c, e.policy); err != nil {
			res.Err = err
			results = append(results, res)
			continue
		}

		res.Action = ActionTrash
		if method == MethodPermanent {
			res.Action = ActionDelete
		}

		if dry {
			res.DryRun = true
			results = append(results, res)
			continue
		}

		// 4. Trash-availability gate. Offer nothing rather than hard-delete.
		// 永久删除不经回收站，其余闸门不变；identity 复检仍先行。
		if method != MethodPermanent && (e.bin == nil || !e.bin.Available()) {
			res.Err = fmt.Errorf("trash backend %q unavailable; refusing to delete (no hard-delete fallback)", e.trashName())
			results = append(results, res)
			continue
		}

		// 5+6. Two-phase delete: re-verify each path's identity, move only the
		// unchanged ones. A drifted path is recorded as a Skip, not an error.
		var moved []trash.Entry
		var skipped []Skip
		if method == MethodPermanent {
			moved, skipped = e.permanentVerified(ctx, c)
		} else {
			moved, skipped = e.trashVerified(ctx, c)
		}
		res.Moved = moved
		res.Skipped = append(res.Skipped, skipped...)
		if len(moved) == 0 && len(skipped) == 0 {
			res.Err = fmt.Errorf("no paths were eligible to move")
		}
		res.FreedBytes = 0
		for _, m := range moved {
			res.FreedBytes += m.Size
		}

		if res.Err == nil {
			postRunCandidate(ctx, c, &res)
		}
		results = append(results, res)
	}
	return results
}

// permanentVerified re-checks every path's identity and permanently removes the
// unchanged ones. Used only when the caller explicitly passes MethodPermanent.
// Identity drift aborts just that path, same as the trash path.
func (e *localExecutor) permanentVerified(ctx context.Context, c scan.Candidate) (moved []trash.Entry, skipped []Skip) {
	for i, p := range c.Paths {
		if ctx.Err() != nil {
			return moved, append(skipped, Skip{Path: p, Reason: ctx.Err().Error()})
		}
		var snap identity.FileIdentity
		if i < len(c.Identity) {
			snap = c.Identity[i]
		}
		if err := identity.Verify(p, snap); err != nil {
			skipped = append(skipped, Skip{Path: p, Reason: err.Error()})
			continue
		}
		fi, statErr := os.Stat(p)
		var sz int64
		if statErr == nil && !fi.IsDir() {
			sz = fi.Size()
		}
		if err := os.RemoveAll(p); err != nil {
			skipped = append(skipped, Skip{Path: p, Reason: err.Error()})
			continue
		}
		moved = append(moved, trash.Entry{OriginalPath: p, TrashedName: "", Size: sz, MovedAt: time.Now().UTC().Format(time.RFC3339)})
	}
	return moved, skipped
}

// trashVerified re-checks every path's identity and moves the unchanged ones to
// the trash. It returns the moved entries and the skipped paths with reasons.
func (e *localExecutor) trashVerified(ctx context.Context, c scan.Candidate) (moved []trash.Entry, skipped []Skip) {
	var toMove []string
	for i, p := range c.Paths {
		var snap identity.FileIdentity
		if i < len(c.Identity) {
			snap = c.Identity[i]
		}
		if err := identity.Verify(p, snap); err != nil {
			skipped = append(skipped, Skip{Path: p, Reason: err.Error()})
			continue
		}
		toMove = append(toMove, p)
	}
	if len(toMove) == 0 {
		return nil, skipped
	}
	m, err := e.bin.Move(ctx, toMove)
	if err != nil {
		// Move is per-path: some may have succeeded. Record a partial failure
		// but keep the moved entries so undo still works for them.
		skipped = append(skipped, Skip{Path: "", Reason: err.Error()})
	}
	return m, skipped
}

func (e *localExecutor) trashName() string {
	if e.bin == nil {
		return "<nil>"
	}
	return e.bin.Name()
}

// UndoReport summarises restoring a previous cleanup run.
type UndoReport struct {
	Restored []string
	Failed   []Skip
	Missing  []string
}

// Undo restores the items a previous Execute moved to trash. It renames each
// trash copy back to its original path, recreating a missing parent directory.
// A trash copy the OS has since emptied is reported as Missing, not Failed.
func (e *localExecutor) Undo(results []Result) *UndoReport {
	rep := &UndoReport{}
	for _, r := range results {
		for _, m := range r.Moved {
			if m.TrashedName == "" {
				rep.Missing = append(rep.Missing, m.OriginalPath)
				continue
			}
			if _, err := os.Lstat(m.TrashedName); err != nil {
				// The trash copy is gone (bin emptied by the OS).
				rep.Missing = append(rep.Missing, m.OriginalPath)
				continue
			}
			dir := filepath.Dir(m.OriginalPath)
			_ = os.MkdirAll(dir, 0o755)
			if err := os.Rename(m.TrashedName, m.OriginalPath); err != nil {
				rep.Failed = append(rep.Failed, Skip{Path: m.OriginalPath, Reason: err.Error()})
				continue
			}
			rep.Restored = append(rep.Restored, m.OriginalPath)
		}
	}
	return rep
}
