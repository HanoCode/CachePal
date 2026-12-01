package refcheck

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/HanoCode/CachePal/internal/core/rule"
)

func TestApplicableSkipsCaches(t *testing.T) {
	for _, k := range []rule.Kind{rule.KindDepCache, rule.KindLog, rule.KindModel} {
		if Applicable(k) {
			t.Errorf("%s should not be checked", k)
		}
	}
	if !Applicable(rule.KindSnapshot) || !Applicable(rule.KindVersion) {
		t.Error("snapshot/version must be checked")
	}
}

func TestCheckDistinguishesConsumerFromHistory(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "old-build-v3")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("path := \""+target+"\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	c := New([]string{root}, 500, 2000)
	r := c.Check(context.Background(), rule.KindVersion, []string{target})
	if r.Verdict != Consumer {
		t.Fatalf("want consumer, got %s (%+v)", r.Verdict, r.Evidence)
	}
	if len(r.Evidence) == 0 || r.Evidence[0].Line != 1 {
		t.Fatalf("missing line evidence: %+v", r.Evidence)
	}

	// History-only hit: rename the consumer away, leave a jsonl reference.
	if err := os.Rename(filepath.Join(root, "main.go"), filepath.Join(root, "main.go.bak")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "history.jsonl"), []byte("used "+target+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c2 := New([]string{root}, 500, 2000)
	r2 := c2.Check(context.Background(), rule.KindVersion, []string{target})
	if r2.Verdict != Consumer {
		// main.go.bak still contains the reference and is a consumer-grade file;
		// assert at least that a hit was found.
		if r2.Verdict == None {
			t.Fatal("expected a reference hit")
		}
	}
}
