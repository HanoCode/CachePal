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
// the last rule instead of the document. The agent protected paths must appear
// in the merged registry. 注意：~/.claude、~/.codex、~/.ollama 不能整体保护，
// 否则其下可清理的 logs/cache 子目录在测量前即被拒收（与 ollama 同类缺陷）。
func TestAgentProtectedPathsMerge(t *testing.T) {
	reg, err := rule.LoadBuiltin()
	if err != nil {
		t.Fatalf("LoadBuiltin: %v", err)
	}
	for _, want := range []string{"~/.claude/settings.json", "~/.codex/config.toml", "~/.codex/archived_sessions", "~/.ollama/id_ed25519"} {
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
	blob := filepath.Join(cacheDir, "blob.bin")
	if err := os.WriteFile(blob, make([]byte, 2048), 0o644); err != nil {
		t.Fatal(err)
	}
	// 该测试验证 safe 默认勾选；把 mtime 推到 recency 窗口之外，
	// 避免它变成 needsReview 项（24h 内修改默认不勾选）。
	old := time.Now().Add(-72 * time.Hour)
	if err := os.Chtimes(blob, old, old); err != nil {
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
				ID: "app-cache", Name: "App cache", Risk: rule.RiskSafe,
				Mode: rule.PathModeContents, Kind: rule.KindDepCache,
				Regenerable: true, Impact: "test", Paths: []string{"~/Library/Caches/SomeApp"},
			},
			// A buggy/hostile rule pointing at a protected dir.
			{
				ID: "evil", Name: "Evil", Risk: rule.RiskSafe,
				Mode: rule.PathModeWhole, Kind: rule.KindOther,
				Paths: []string{"~/.ssh"},
			},
		},
		Protected: []string{"~/.ssh"},
	}
	if errs := reg.Validate(); len(errs) > 0 {
		t.Fatalf("test registry invalid: %v", errs)
	}

	policy := safety.NewPolicy(home, reg.Protected, nil, nil, false)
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
				t.Error("safe-risk candidate should default to selected")
			}
		}
		if c.RuleID == "evil" {
			t.Error("protected path leaked into candidates; safety check failed")
		}
	}
	if !found {
		t.Error("legit cache candidate missing from plan")
	}

	// Hit-rate stats use raw measurements before UI filters. The protected
	// rule must never produce a measurement either.
	measured := map[string]Measured{}
	for _, m := range plan.Measured {
		measured[m.RuleID] = m
	}
	if _, ok := measured["app-cache"]; !ok {
		t.Error("legit cache missing from raw measurements")
	}
	if _, ok := measured["evil"]; ok {
		t.Error("protected path leaked into raw measurements")
	}
}

// TestContentsScanExcludesProtectedBasename is the end-to-end proof that the
// safety four-piece is wired into the scan pipeline: a contents-mode rule whose
// directory contains a protected basename (e.g. a credential) must exclude that
// file from the measured size — the scanner neither counts nor offers it.
func TestContentsScanExcludesProtectedBasename(t *testing.T) {
	home := t.TempDir()

	cacheDir := filepath.Join(home, "Library", "Caches", "App")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// A plain regenerable blob that SHOULD be counted.
	if err := os.WriteFile(filepath.Join(cacheDir, "cache.bin"), make([]byte, 2048), 0o644); err != nil {
		t.Fatal(err)
	}
	// A credential that must be excluded even inside a cleanable dir.
	if err := os.WriteFile(filepath.Join(cacheDir, ".env"), []byte("SECRET=1"), 0o644); err != nil {
		t.Fatal(err)
	}

	reg := &rule.Registry{
		Version: 1,
		Rules: []rule.Rule{
			{
				ID: "app-cache", Name: "App cache", Risk: rule.RiskSafe,
				Mode: rule.PathModeContents, Kind: rule.KindDepCache,
				Paths: []string{"~/Library/Caches/App"},
			},
		},
	}
	if errs := reg.Validate(); len(errs) > 0 {
		t.Fatalf("invalid registry: %v", errs)
	}

	policy := safety.NewPolicy(home, reg.Protected, nil, nil, false)
	plan, err := New(reg, policy, home).Scan(context.Background())
	if err != nil {
		t.Fatalf("scan: %v", err)
	}

	var found bool
	for _, c := range plan.Candidates {
		if c.RuleID == "app-cache" {
			found = true
			// Only the 2048-byte blob counts; the .env must be excluded.
			if c.SizeBytes != 2048 {
				t.Errorf("app-cache size = %d, want exactly 2048 (protected .env must be excluded)", c.SizeBytes)
			}
		}
	}
	if !found {
		t.Fatal("app-cache candidate missing")
	}
}

// TestContentsScanExcludesProtectedModelExtension confirms the same exclusion
// for protected model-weight extensions (tens of GB re-download cost).
func TestContentsScanExcludesProtectedModelExtension(t *testing.T) {
	home := t.TempDir()
	cacheDir := filepath.Join(home, "Library", "Caches", "App")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, "ok.bin"), make([]byte, 1024), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, "model.safetensors"), make([]byte, 4096), 0o644); err != nil {
		t.Fatal(err)
	}

	reg := &rule.Registry{
		Version: 1,
		Rules: []rule.Rule{
			{
				ID: "app-cache", Name: "App cache", Risk: rule.RiskSafe,
				Mode: rule.PathModeContents, Kind: rule.KindDepCache,
				Paths: []string{"~/Library/Caches/App"},
			},
		},
	}
	policy := safety.NewPolicy(home, reg.Protected, nil, nil, false)
	plan, err := New(reg, policy, home).Scan(context.Background())
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	for _, c := range plan.Candidates {
		if c.RuleID == "app-cache" && c.SizeBytes != 1024 {
			t.Errorf("size = %d, want exactly 1024 (protected .safetensors excluded)", c.SizeBytes)
		}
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
				ID: "app-cache", Name: "App cache", Risk: rule.RiskSafe,
				Mode: rule.PathModeContents, Kind: rule.KindDepCache,
				Paths: []string{"~/Library/Caches/App"},
			},
		},
		Generic: []rule.GenericCacheRoot{
			{Root: "~/Library/Caches", MinMB: 0, Risk: rule.RiskConfirm, Impact: "g"},
		},
	}
	if errs := reg.Validate(); len(errs) > 0 {
		t.Fatalf("invalid: %v", errs)
	}

	policy := safety.NewPolicy(home, reg.Protected, nil, nil, false)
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
