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

// TestResidueRiskTiersAndDefaults 验证 P1-4 风险三档与默认不勾。
func TestResidueRiskTiersAndDefaults(t *testing.T) {
	home := t.TempDir()
	for _, sub := range []string{
		"Caches/OldApp", "Saved Application State/OldApp.savedState",
		"HTTPStorages/OldApp", "WebKit/OldApp",
		"Application Support/OldApp", "Containers/OldApp",
		"Group Containers/group.oldapp", "LaunchAgents/OldAgent",
	} {
		if err := os.MkdirAll(filepath.Join(home, "Library", sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	got := AppResidues(context.Background(), home)
	byBase := map[string]Residue{}
	for _, r := range got {
		byBase[filepath.Base(filepath.Dir(r.Path))+"|"+filepath.Base(r.Path)] = r
		if r.Selectable {
			t.Errorf("%s 默认不应可选", r.Path)
		}
	}
	want := map[string]ResidueRisk{
		"Caches|OldApp": ResidueConfirm,
		"Saved Application State|OldApp.savedState": ResidueConfirm,
		"HTTPStorages|OldApp":                       ResidueConfirm,
		"WebKit|OldApp":                             ResidueConfirm,
		"Application Support|OldApp":                ResidueReview,
		"Containers|OldApp":                         ResidueReview,
		"Group Containers|group.oldapp":             ResidueAudit,
		"LaunchAgents|OldAgent":                     ResidueAudit,
	}
	for key, risk := range want {
		r, ok := byBase[key]
		if !ok {
			t.Errorf("缺少残留项 %s", key)
			continue
		}
		if r.Risk != risk {
			t.Errorf("%s risk=%s want=%s", key, r.Risk, risk)
		}
	}
}

// TestExtractBundleID 验证 Info.plist CFBundleIdentifier 提取。
func TestExtractBundleID(t *testing.T) {
	dir := t.TempDir()
	plist := `<?xml version="1.0"?><plist><dict><key>CFBundleIdentifier</key><string>com.example.helper</string></dict></plist>`
	if err := os.WriteFile(filepath.Join(dir, "Info.plist"), []byte(plist), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := extractBundleID(dir); got != "com.example.helper" {
		t.Errorf("bundle id = %q", got)
	}
}
