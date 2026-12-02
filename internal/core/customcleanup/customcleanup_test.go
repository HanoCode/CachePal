package customcleanup

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func int64p(v int64) *int64 { return &v }

func fixtureRule(root string) Rule {
	return Rule{
		SchemaVersion: SchemaVersion, ID: "test-rule", Name: "Temp files",
		Roots: []string{root}, NamePatterns: []string{"*.tmp"},
		MinimumBytes: int64p(1), MaximumBytes: int64p(1024 * 1024),
		ModifiedTime: ModifiedTime{Mode: ModifiedModeAny}, Recursive: true,
	}
}

func TestValidateRejectsUnsafeRules(t *testing.T) {
	base := fixtureRule("/tmp")
	cases := []struct {
		name   string
		mutate func(*Rule)
	}{
		{"relative root", func(r *Rule) { r.Roots = []string{"relative"} }},
		{"parent traversal", func(r *Rule) { r.Roots = []string{"/tmp/../etc"} }},
		{"path glob", func(r *Rule) { r.NamePatterns = []string{"nested/*.tmp"} }},
		{"double star", func(r *Rule) { r.NamePatterns = []string{"**.tmp"} }},
		{"inconsistent size", func(r *Rule) { r.MinimumBytes, r.MaximumBytes = int64p(200), int64p(100) }},
		{"invalid age", func(r *Rule) { r.ModifiedTime = ModifiedTime{Mode: ModifiedModeOlder, Days: 0} }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := base
			r.Roots = append([]string{}, base.Roots...)
			r.NamePatterns = append([]string{}, base.NamePatterns...)
			tc.mutate(&r)
			if err := Validate(Preferences{SchemaVersion: SchemaVersion, Rules: []Rule{r}}); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
}

func TestScanMatchesGlobSizeAndRecursion(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(path string, size int64) {
		if err := os.WriteFile(path, make([]byte, size), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(root, "a.tmp"), 10)
	write(filepath.Join(root, "b.log"), 10)
	write(filepath.Join(sub, "c.tmp"), 20)

	rule := fixtureRule(root)
	prefs := Preferences{SchemaVersion: SchemaVersion, Rules: []Rule{rule}}
	result, err := Scan(context.Background(), prefs.Rules, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 2 {
		t.Fatalf("want 2 matches, got %d", len(result.Files))
	}

	rule.Recursive = false
	result, err = Scan(context.Background(), []Rule{rule}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 1 || result.Files[0].Name != "a.tmp" {
		t.Fatalf("non-recursive scan changed: %+v", result.Files)
	}
}

func TestScanEmptyDirsAndMissingRoots(t *testing.T) {
	root := t.TempDir()
	empty := filepath.Join(root, "empty")
	if err := os.Mkdir(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	rule := fixtureRule(root)
	rule.RemoveEmptyDirectories = true
	rule.Roots = []string{root, filepath.Join(root, "gone")}
	result, err := Scan(context.Background(), []Rule{rule}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.MissingRoots != 1 {
		t.Fatalf("want 1 missing root, got %d", result.MissingRoots)
	}
	if len(result.EmptyDirectories) != 1 || result.EmptyDirectories[0] != empty {
		t.Fatalf("want empty dir %q, got %v", empty, result.EmptyDirectories)
	}
}

func TestMatchesModifiedTime(t *testing.T) {
	rule := fixtureRule("/tmp")
	now := time.Now()
	old := now.Add(-10 * 24 * time.Hour)
	rule.ModifiedTime = ModifiedTime{Mode: ModifiedModeOlder, Days: 30}
	if Matches(&rule, "a.tmp", 10, old, now) {
		t.Fatal("10-day-old file must not match olderThan 30")
	}
	rule.ModifiedTime = ModifiedTime{Mode: ModifiedModeNewer, Days: 30}
	if !Matches(&rule, "a.tmp", 10, old, now) {
		t.Fatal("10-day-old file must match newerThan 30")
	}
}
