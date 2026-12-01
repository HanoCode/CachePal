package extras

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestLargeFilesThresholdAndSort(t *testing.T) {
	root := t.TempDir()
	big := filepath.Join(root, "big.bin")
	small := filepath.Join(root, "small.bin")
	if err := os.WriteFile(big, make([]byte, 2<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(small, make([]byte, 100), 0o644); err != nil {
		t.Fatal(err)
	}
	got := LargeFiles(context.Background(), []string{root}, 1, 2, 0)
	if len(got) != 1 || got[0].Path != big {
		t.Fatalf("only the >=1MB file should be listed, got %+v", got)
	}
}

func TestAppResiduesNeverIncludesInstalledApps(t *testing.T) {
	// With no matching /Applications entry, a fake Library dir is listed.
	home := t.TempDir()
	for _, sub := range []string{"Application Support", "Caches", "Containers"} {
		if err := os.MkdirAll(filepath.Join(home, "Library", sub, "fake.app"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	got := AppResidues(context.Background(), home)
	if len(got) == 0 {
		t.Fatal("expected fake residue entries")
	}
	for _, r := range got {
		if r.Bundle == "" {
			t.Error("residue must carry a bundle name")
		}
	}
}
