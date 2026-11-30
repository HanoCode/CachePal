package clean

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/HanoCode/CachePal/internal/core/scan"
	"github.com/HanoCode/CachePal/internal/core/safety"
)

// TestDryRunDoesNotDelete confirms the executor's dry-run reports intent
// without touching the filesystem.
func TestDryRunDoesNotDelete(t *testing.T) {
	home := t.TempDir()
	target := filepath.Join(home, "cache")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(target, "x.bin")
	if err := os.WriteFile(f, make([]byte, 1024), 0o644); err != nil {
		t.Fatal(err)
	}

	policy := safety.NewPolicy(home, nil, nil, false)
	cand := scan.Candidate{
		RuleID: "t", Paths: []string{target}, SizeBytes: 1024, Tier: "primary",
	}
	results := NewLocal(policy).Execute(context.Background(), []scan.Candidate{cand}, true)
	if len(results) != 1 {
		t.Fatalf("results = %d, want 1", len(results))
	}
	r := results[0]
	if !r.DryRun {
		t.Error("expected dry-run result")
	}
	if r.Err != nil {
		t.Fatalf("dry-run returned error: %v", r.Err)
	}
	if _, err := os.Stat(f); err != nil {
		t.Fatalf("dry-run deleted the file: %v", err)
	}
}

// TestProtectedPathRefused confirms the executor's safety gate blocks a
// candidate pointing at a protected directory, in dry-run and for real.
func TestProtectedPathRefused(t *testing.T) {
	home := t.TempDir()
	protected := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(protected, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(protected, "id_rsa"), []byte("k"), 0o600); err != nil {
		t.Fatal(err)
	}

	policy := safety.NewPolicy(home, []string{"~/.ssh"}, nil, false)
	cand := scan.Candidate{
		RuleID: "evil", Paths: []string{protected}, SizeBytes: 1, Tier: "primary",
	}
	for _, dry := range []bool{true, false} {
		results := NewLocal(policy).Execute(context.Background(), []scan.Candidate{cand}, dry)
		if len(results) != 1 {
			t.Fatalf("dry=%v: results = %d, want 1", dry, len(results))
		}
		if results[0].Err == nil {
			t.Errorf("dry=%v: protected path not refused", dry)
		}
	}
	// The file must still exist.
	if _, err := os.Stat(filepath.Join(protected, "id_rsa")); err != nil {
		t.Fatalf("protected file was touched: %v", err)
	}
}

// TestRealDeletionNotYetImplemented documents the current boundary: dry-run
// works, real deletion is an explicit error rather than a silent no-op.
func TestRealDeletionNotYetImplemented(t *testing.T) {
	home := t.TempDir()
	target := filepath.Join(home, "cache")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	policy := safety.NewPolicy(home, nil, nil, false)
	cand := scan.Candidate{RuleID: "t", Paths: []string{target}, Tier: "primary"}
	results := NewLocal(policy).Execute(context.Background(), []scan.Candidate{cand}, false)
	if len(results) != 1 || results[0].Err == nil {
		t.Fatalf("expected explicit not-implemented error, got %+v", results)
	}
}
