package scan

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/HanoCode/CachePal/internal/core/rule"
	"github.com/HanoCode/CachePal/internal/core/safety"
)

// TestLoadBuiltinValidates confirms the embedded rules parse and pass
// validation. This is the gate that keeps the shipped rule file honest.
func TestLoadBuiltinValidates(t *testing.T) {
	reg, err := rule.LoadBuiltin()
	if err != nil {
		t.Fatalf("LoadBuiltin: %v", err)
	}
	if errs := reg.Validate(); len(errs) > 0 {
		for _, e := range errs {
			t.Errorf("invalid rule: %v", e)
		}
	}
	if len(reg.Rules) == 0 {
		t.Fatal("no rules loaded from builtin registry")
	}
	t.Logf("loaded %d rules, %d protected paths", len(reg.Rules), len(reg.Protected))
}

// TestAgentProtectedPathsMerge guards against the TOML-ordering gotcha where a
// root-level "protected" key placed AFTER a [[rules]] table gets swallowed into
// the last rule instead of the document. The agent protected paths (~/.claude,
// ~/.codex, ~/.ollama) must appear in the merged registry.
func TestAgentProtectedPathsMerge(t *testing.T) {
	reg, err := rule.LoadBuiltin()
	if err != nil {
		t.Fatalf("LoadBuiltin: %v", err)
	}
	for _, want := range []string{"~/.claude", "~/.codex", "~/.ollama"} {
		found := false
		for _, p := range reg.Protected {
			if p == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("agent protected path %q missing from merged registry (TOML ordering bug?)", want)
		}
	}
}

// TestScanMeasuresAndRespectsSafety scans a fake home containing a cache dir
// and a protected dir. The cache must appear as a candidate; the protected dir
// must never be measured even if a rule points at it.
func TestScanMeasuresAndRespectsSafety(t *testing.T) {
	home := t.TempDir()

	// Build a fake cache with known content (~2 KB).
	cacheDir := filepath.Join(home, "Library", "Caches", "SomeApp")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, "blob.bin"), make([]byte, 2048), 0o644); err != nil {
		t.Fatal(err)
	}

	// Build a protected dir with content that must NOT be measured.
	secret := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(secret, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(secret, "id_rsa"), []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}

	reg := &rule.Registry{
		Version: 1,
		Rules: []rule.Rule{
			{
				ID: "app-cache", Name: "App cache", Tier: rule.TierPrimary,
				Mode: rule.PathModeContents, DataType: rule.DataTypeCache,
				Regenerable: true, Impact: "test", Paths: []string{"~/Library/Caches/SomeApp"},
			},
			// A buggy/hostile rule pointing at a protected dir.
			{
				ID: "evil", Name: "Evil", Tier: rule.TierPrimary,
				Mode: rule.PathModeWhole, DataType: rule.DataTypeGeneric,
				Paths: []string{"~/.ssh"},
			},
		},
		Protected: []string{"~/.ssh"},
	}
	if errs := reg.Validate(); len(errs) > 0 {
		t.Fatalf("test registry invalid: %v", errs)
	}

	policy := safety.NewPolicy(home, reg.Protected, nil, false)
	plan, err := New(reg, policy, home).Scan(context.Background())
	if err != nil {
		t.Fatalf("scan: %v", err)
	}

	// The legit cache must be present and measured.
	found := false
	for _, c := range plan.Candidates {
		if c.RuleID == "app-cache" {
			found = true
			if c.SizeBytes < 2048 {
				t.Errorf("app-cache size = %d, want >= 2048", c.SizeBytes)
			}
			if !c.Selected {
				t.Error("primary-tier candidate should default to selected")
			}
		}
		if c.RuleID == "evil" {
			t.Error("protected path leaked into candidates; safety check failed")
		}
	}
	if !found {
		t.Error("legit cache candidate missing from plan")
	}
}

// TestGenericRootDoesNotDoubleCount confirms a generic cache root does not
// claim space already attributed to a specific rule pointing inside it. Here a
// rule targets ~/Library/Caches/App directly; the generic ~/Library/Caches root
// (also configured) must not add that same space a second time.
func TestGenericRootDoesNotDoubleCount(t *testing.T) {
	home := t.TempDir()

	// A specific app cache (2 KB) that a rule will claim.
	appCache := filepath.Join(home, "Library", "Caches", "App")
	if err := os.MkdirAll(appCache, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appCache, "b.bin"), make([]byte, 2048), 0o644); err != nil {
		t.Fatal(err)
	}
	// A separate, unclaimed cache (1 KB) only the generic root covers.
	other := filepath.Join(home, "Library", "Caches", "OtherApp")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, "c.bin"), make([]byte, 1024), 0o644); err != nil {
		t.Fatal(err)
	}

	reg := &rule.Registry{
		Version: 1,
		Rules: []rule.Rule{
			{
				ID: "app-cache", Name: "App cache", Tier: rule.TierPrimary,
				Mode: rule.PathModeContents, DataType: rule.DataTypeCache,
				Paths: []string{"~/Library/Caches/App"},
			},
		},
		Generic: []rule.GenericCacheRoot{
			{Root: "~/Library/Caches", MinMB: 0, Tier: rule.TierOptional, Impact: "g"},
		},
	}
	if errs := reg.Validate(); len(errs) > 0 {
		t.Fatalf("invalid: %v", errs)
	}

	policy := safety.NewPolicy(home, reg.Protected, nil, false)
	plan, err := New(reg, policy, home).Scan(context.Background())
	if err != nil {
		t.Fatalf("scan: %v", err)
	}

	// Total must be ~3 KB (2 KB rule + 1 KB unclaimed generic), NOT 4 KB
	// (which would mean the app cache counted twice).
	if plan.TotalBytes > 3072+512 { // generous slack for FS overhead
		t.Errorf("total = %d, looks like the app cache was double-counted (want ~3072)", plan.TotalBytes)
	}
	var sawGeneric bool
	for _, c := range plan.Candidates {
		if c.RuleID == "generic:Caches" {
			sawGeneric = true
			if c.SizeBytes > 2048 { // should hold only the unclaimed OtherApp
				t.Errorf("generic root size = %d, still includes claimed app cache", c.SizeBytes)
			}
		}
	}
	if !sawGeneric {
		t.Log("note: generic root omitted entirely (all its entries were claimed)")
	}
}
