package clean

import (
	"context"
	"fmt"
	"sort"
	"sync"

	"github.com/HanoCode/CachePal/internal/core/scan"
	"github.com/HanoCode/CachePal/internal/core/safety"
)

// Hook allows a rule to inject custom logic at specific points in the cleanup
// lifecycle. Hooks are optional: rules without a matching hook use the default
// execution path. This lets 90% of tools stay pure-data (TOML), while the 10%
// that need procedural logic declare a hook by name.
//
// Hooks are registered by name via RegisterHook (typically in an init()), and
// rules reference them via the `hook` field. The name is the stable bridge
// between the data (rule) and behavior (hook).
//
// CRITICAL SAFETY CONSTRAINT: hooks may SKIP or DELAY cleanup (PreCheck
// returns error), but they may NEVER override the safety policy. The safety
// layer remains the final gate. A hook cannot cause a protected path to be
// deleted, cannot modify the target paths of a candidate, and cannot execute
// arbitrary shell strings.
type Hook struct {
	// PreCheck runs before cleanup is attempted. Return an error to skip
	// this candidate (e.g. "process is running", "not safe to clean now").
	// The error will be recorded in the result and cleanup will not proceed.
	PreCheck func(ctx context.Context, cand scan.Candidate, policy *safety.Policy) error

	// PostRun runs after cleanup (if it succeeded). Useful for logging,
	// metrics, or triggering follow-up actions. Errors here are recorded
	// but do not fail the cleanup.
	PostRun func(ctx context.Context, cand scan.Candidate, res *Result)
}

// hookRegistry holds registered hooks by name. Global because hooks are
// wired in init() functions spread across the builtin package, and we want
// them available without threading a registry through every call.
var hookRegistry = struct {
	sync.RWMutex
	hooks map[string]Hook
}{
	hooks: make(map[string]Hook),
}

// RegisterHook adds a named hook to the registry. Registering the same name
// twice replaces the previous entry (last-wins), which is convenient for
// tests but should be avoided in production code.
func RegisterHook(name string, h Hook) {
	hookRegistry.Lock()
	defer hookRegistry.Unlock()
	hookRegistry.hooks[name] = h
}

// LookupHook returns the hook registered under name, or nil if none.
func LookupHook(name string) *Hook {
	hookRegistry.RLock()
	defer hookRegistry.RUnlock()
	if h, ok := hookRegistry.hooks[name]; ok {
		return &h
	}
	return nil
}

// RegisteredHooks returns the sorted list of registered hook names. Useful
// for debugging and for validation (report a rule that references a hook
// that doesn't exist).
func RegisteredHooks() []string {
	hookRegistry.RLock()
	defer hookRegistry.RUnlock()
	names := make([]string, 0, len(hookRegistry.hooks))
	for name := range hookRegistry.hooks {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// preCheckCandidate runs the candidate's rule-level hook (if any) before
// cleanup. Returns the hook's error, or nil if no hook / no PreCheck /
// PreCheck succeeded.
func preCheckCandidate(ctx context.Context, cand scan.Candidate, policy *safety.Policy) error {
	if cand.HookName == "" {
		return nil
	}
	hook := LookupHook(cand.HookName)
	if hook == nil || hook.PreCheck == nil {
		return nil
	}
	if err := hook.PreCheck(ctx, cand, policy); err != nil {
		return fmt.Errorf("hook %q pre-check failed: %w", cand.HookName, err)
	}
	return nil
}

// postRunCandidate runs the candidate's rule-level hook (if any) after cleanup.
func postRunCandidate(ctx context.Context, cand scan.Candidate, res *Result) {
	if cand.HookName == "" {
		return
	}
	hook := LookupHook(cand.HookName)
	if hook == nil || hook.PostRun == nil {
		return
	}
	hook.PostRun(ctx, cand, res)
}
