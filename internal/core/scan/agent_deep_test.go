package scan

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/HanoCode/CachePal/internal/core/rule"
	"github.com/HanoCode/CachePal/internal/core/safety"
)

// TestExpandRecursiveGlob verifies the `**` pattern used by agent_deep.toml
// (e.g. ~/.claude/projects/**/*.jsonl). filepath.Glob has no `**`, so the
// scanner walks from the base and matches the final component at any depth.
func TestExpandRecursiveGlob(t *testing.T) {
	root := t.TempDir()
	for _, rel := range []string{
		filepath.Join("a", "one.jsonl"),
		filepath.Join("a", "b", "two.jsonl"),
		filepath.Join("a", "b", "skip.txt"),
	} {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	got, err := expandRecursiveGlob(context.Background(), filepath.Join(root, "**", "*.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 jsonl files at any depth, got %d: %v", len(got), got)
	}
	for _, p := range got {
		if filepath.Ext(p) != ".jsonl" {
			t.Errorf("non-jsonl match: %s", p)
		}
	}
}

// TestRuleMinAgeDaysOverridesGlobal verifies a rule-level retention window
// takes precedence over the global keepRecentDays. A 10-day-old cache is
// filtered by a 30-day global window but kept by a 1-day rule window.
func TestRuleMinAgeDaysOverridesGlobal(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "deep-cache")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "blob.bin"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-10 * 24 * time.Hour)
	if err := os.Chtimes(dir, old, old); err != nil {
		t.Fatal(err)
	}

	reg := &rule.Registry{Rules: []rule.Rule{{
		ID: "deep", Name: "Deep", Risk: rule.RiskSafe,
		Paths: []string{dir}, Mode: rule.PathModeContents, MinAgeDays: 1,
	}}}
	sp := safety.NewPolicy(home, nil, nil, nil, false)

	plan, err := New(reg, sp, home).WithMinAge(30).Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Candidates) != 1 || plan.Candidates[0].RuleID != "deep" {
		t.Fatalf("rule-level MinAgeDays should override global 30d, got %+v", plan.Candidates)
	}
}
