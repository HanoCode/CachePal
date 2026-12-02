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

func TestContentsCandidateKeepsRootAndExpandsSafeTargets(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, "cache")
	sub := filepath.Join(root, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-72 * time.Hour)
	for _, p := range []string{
		filepath.Join(root, "ok.bin"),
		filepath.Join(sub, "ok.bin"),
		filepath.Join(sub, "auth.json"),
	} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}

	reg := &rule.Registry{Version: 1, Rules: []rule.Rule{{
		ID: "contents", Name: "contents", Risk: rule.RiskSafe,
		Mode: rule.PathModeContents, Kind: rule.KindDepCache, Paths: []string{root},
	}}}
	plan, err := New(reg, safety.NewPolicy(home, nil, nil, nil, false), home).Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Candidates) != 1 {
		t.Fatalf("candidates = %d, want 1", len(plan.Candidates))
	}
	c := plan.Candidates[0]
	if len(c.Paths) != 1 || c.Paths[0] != root {
		t.Fatalf("measure paths = %v, want root %s", c.Paths, root)
	}
	if c.PathMode != rule.PathModeContents {
		t.Fatalf("path mode = %q", c.PathMode)
	}
	want := map[string]bool{
		filepath.Join(root, "ok.bin"):   true,
		filepath.Join(sub, "ok.bin"):    true,
		filepath.Join(sub, "auth.json"): false,
		root:                            false,
	}
	for _, p := range c.ExecutePaths {
		if _, ok := want[p]; !ok {
			t.Errorf("unexpected execute path %q", p)
		}
		delete(want, p)
	}
	for p := range want {
		if want[p] {
			t.Errorf("missing execute path %q", p)
		}
	}
	if len(c.Identity) != len(c.ExecutePaths) {
		t.Errorf("identity count %d != execute path count %d", len(c.Identity), len(c.ExecutePaths))
	}
}
