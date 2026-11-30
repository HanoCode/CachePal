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

	"github.com/HanoCode/CachePal/internal/core/scan"
	"github.com/HanoCode/CachePal/internal/core/safety"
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
	RuleID     string
	Action     Action
	DryRun     bool
	Paths      []string
	FreedBytes int64
	// Err is non-nil if the candidate could not be cleaned.
	Err error
}

// Executor performs cleanup. It is intentionally narrow so a future
// privileged (elevated-helper) implementation can satisfy it without
// changing callers.
type Executor interface {
	// Execute cleans the given candidates. When dry is true it only
	// reports what would happen. ctx allows cancellation and is passed to
	// any rule-level hooks.
	Execute(ctx context.Context, candidates []scan.Candidate, dry bool) []Result
}

// localExecutor runs cleanup in-process with normal user permissions.
type localExecutor struct {
	policy *safety.Policy
}

// NewLocal returns an Executor that operates in this process.
func NewLocal(policy *safety.Policy) Executor {
	return &localExecutor{policy: policy}
}

// Execute implements Executor. Currently it only supports dry-run; real
// deletion returns an explicit "not implemented" error rather than silently
// doing nothing, so a caller cannot mistake a no-op for success.
//
// Execution order per candidate:
//  1. Safety gate (policy.CheckAll) — non-negotiable, always first.
//  2. Hook PreCheck — may veto cleanup for rule-specific reasons.
//  3. Dry-run short-circuit (if dry).
//  4. Actual cleanup (not yet implemented).
//  5. Hook PostRun — follow-up after a successful cleanup.
func (e *localExecutor) Execute(ctx context.Context, candidates []scan.Candidate, dry bool) []Result {
	results := make([]Result, 0, len(candidates))
	for _, c := range candidates {
		res := Result{
			RuleID:     c.RuleID,
			Paths:      c.Paths,
			FreedBytes: c.SizeBytes,
		}

		// Safety gate: refuse the candidate entirely if any path violates
		// policy. This runs before hooks so no hook can bypass it.
		if err := e.policy.CheckAll(c.Paths); err != nil {
			res.Err = err
			results = append(results, res)
			continue
		}

		// Hook PreCheck: rule-specific logic may veto cleanup (e.g. "process
		// still running"). The hook cannot modify c.Paths or override safety;
		// it can only cause cleanup to be skipped.
		if err := preCheckCandidate(ctx, c, e.policy); err != nil {
			res.Err = err
			results = append(results, res)
			continue
		}

		// Choose action by tier: safe items default to trash (recoverable),
		// though in this round we do not perform real operations.
		res.Action = ActionTrash

		if dry {
			res.DryRun = true
			results = append(results, res)
			continue
		}

		// Real deletion is not wired in this round.
		res.Err = fmt.Errorf("execute: real deletion not implemented yet (dry-run only)")

		// PostRun only fires when cleanup itself succeeded; with the
		// not-implemented error above it will not run yet.
		if res.Err == nil {
			postRunCandidate(ctx, c, &res)
		}
		results = append(results, res)
	}
	return results
}
