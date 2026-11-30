package clean

import (
	"context"
	"errors"
	"testing"

	"github.com/HanoCode/CachePal/internal/core/rule"
	"github.com/HanoCode/CachePal/internal/core/safety"
	"github.com/HanoCode/CachePal/internal/core/scan"
)

func resetHooks() {
	hookRegistry.Lock()
	hookRegistry.hooks = make(map[string]Hook)
	hookRegistry.Unlock()
}

// TestRegisterAndLookupHook confirms the basic registration contract.
func TestRegisterAndLookupHook(t *testing.T) {
	resetHooks()
	called := false
	RegisterHook("demo", Hook{PreCheck: func(context.Context, scan.Candidate, *safety.Policy) error {
		called = true
		return nil
	}})
	if LookupHook("demo") == nil {
		t.Fatal("LookupHook(\"demo\") = nil, want registered hook")
	}
	if LookupHook("missing") != nil {
		t.Fatal("LookupHook(\"missing\") != nil, want nil")
	}
	names := RegisteredHooks()
	if len(names) != 1 || names[0] != "demo" {
		t.Fatalf("RegisteredHooks() = %v, want [demo]", names)
	}

	policy := safety.NewPolicy(t.TempDir(), nil, nil, nil, false)
	cand := scan.Candidate{RuleID: "t", HookName: "demo"}
	if err := preCheckCandidate(context.Background(), cand, policy); err != nil {
		t.Fatalf("preCheckCandidate: %v", err)
	}
	if !called {
		t.Error("hook PreCheck was not invoked")
	}
}

// TestHookVetoIsolation proves the safety invariant: a hook is invoked only
// when referenced by name, and its veto only skips that one candidate. It
// cannot affect candidates with a different HookName.
func TestHookVetoIsolation(t *testing.T) {
	resetHooks()
	veto := errors.New("veto")
	RegisterHook("veto", Hook{PreCheck: func(context.Context, scan.Candidate, *safety.Policy) error {
		return veto
	}})

	policy := safety.NewPolicy(t.TempDir(), nil, nil, nil, false)
	ex := NewLocal(policy, &fakeTrash{available: true})

	targeted := scan.Candidate{RuleID: "a", HookName: "veto", Risk: rule.RiskSafe}
	untouched := scan.Candidate{RuleID: "b", HookName: "", Risk: rule.RiskSafe}

	results := ex.Execute(context.Background(), []scan.Candidate{targeted, untouched}, true, MethodTrash)
	if len(results) != 2 {
		t.Fatalf("results = %d, want 2", len(results))
	}
	// Candidate "a" is vetoed by the hook.
	if results[0].Err == nil {
		t.Error("candidate a should be vetoed by its hook")
	}
	if !errors.Is(results[0].Err, veto) {
		t.Errorf("candidate a err = %v, want veto", results[0].Err)
	}
	// Candidate "b" has no hook; it proceeds to dry-run without error.
	if results[1].Err != nil {
		t.Errorf("candidate b err = %v, want nil (no hook, dry-run ok)", results[1].Err)
	}
	if !results[1].DryRun {
		t.Error("candidate b should be a dry-run result")
	}
}

// TestPreCheckOnlyCannotBypassSafety confirms hooks can never cause a
// protected path to be cleaned: the safety gate runs before PreCheck and
// its refusal stands regardless of the hook.
func TestPreCheckOnlyCannotBypassSafety(t *testing.T) {
	resetHooks()
	bypass := false
	RegisterHook("bypass", Hook{PreCheck: func(context.Context, scan.Candidate, *safety.Policy) error {
		bypass = true
		return nil // hook says "all clear" — but safety must still refuse
	}})

	home := t.TempDir()
	protected := home
	policy := safety.NewPolicy(home, []string{protected}, nil, nil, false)
	cand := scan.Candidate{RuleID: "x", HookName: "bypass", Paths: []string{protected}, Risk: rule.RiskSafe}

	results := NewLocal(policy, &fakeTrash{available: true}).Execute(context.Background(), []scan.Candidate{cand}, true, MethodTrash)
	if len(results) != 1 {
		t.Fatalf("results = %d, want 1", len(results))
	}
	if bypass {
		t.Error("hook PreCheck ran even though safety should have refused first")
	}
	if results[0].Err == nil {
		t.Fatal("protected path was not refused; safety gate bypassed by hook ordering")
	}
}
