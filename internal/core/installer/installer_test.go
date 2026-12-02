package installer

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestScanFindsMacInstallers(t *testing.T) {
	old := runtimeGOOS
	runtimeGOOS = func() string { return "darwin" }
	t.Cleanup(func() { runtimeGOOS = old })

	dir := t.TempDir()
	files := map[string]int64{
		"Photoshop_2024.dmg": 1200,
		"setup.zip":          300,
		"random.zip":         900,
		"notes.txt":          10,
	}
	for name, size := range files {
		if err := os.WriteFile(filepath.Join(dir, name), make([]byte, size), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	res, err := Scan(context.Background(), []string{dir}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 2 {
		t.Fatalf("期望 2 个安装包，得到 %d: %#v", len(res.Items), res.Items)
	}
	if res.Items[0].Name != "Photoshop_2024.dmg" {
		t.Fatalf("应按大小降序，得到 %s", res.Items[0].Name)
	}
}

func TestScanWindowsMSIRequiresAgeAndSignature(t *testing.T) {
	old := runtimeGOOS
	runtimeGOOS = func() string { return "windows" }
	t.Cleanup(func() { runtimeGOOS = old })

	dir := t.TempDir()
	valid := filepath.Join(dir, "old.msi")
	if err := os.WriteFile(valid, append([]byte{0xd0, 0xcf, 0x11, 0xe0, 0xa1, 0xb1, 0x1a, 0xe1}, make([]byte, 16)...), 0o600); err != nil {
		t.Fatal(err)
	}
	oldTime := time.Now().Add(-30 * 24 * time.Hour)
	if err := os.Chtimes(valid, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "fresh.msi"), append([]byte{0xd0, 0xcf, 0x11, 0xe0, 0xa1, 0xb1, 0x1a, 0xe1}, make([]byte, 16)...), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "broken.msi"), []byte("not an installer"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(dir, "broken.msi"), oldTime, oldTime); err != nil {
		t.Fatal(err)
	}

	res, err := Scan(context.Background(), []string{dir}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 1 || res.Items[0].Name != "old.msi" {
		t.Fatalf("只应保留过期且签名正确的 MSI，得到 %#v", res.Items)
	}
}

func TestProtectedPathsAreSkipped(t *testing.T) {
	old := runtimeGOOS
	runtimeGOOS = func() string { return "darwin" }
	t.Cleanup(func() { runtimeGOOS = old })

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.dmg"), make([]byte, 10), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := Scan(context.Background(), []string{dir}, func(string) error { return os.ErrPermission })
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 0 {
		t.Fatalf("受保护路径应跳过，得到 %#v", res.Items)
	}
}
