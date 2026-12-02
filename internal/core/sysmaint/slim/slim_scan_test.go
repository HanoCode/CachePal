package slim

import (
	"os"
	"path/filepath"
	"testing"
)

// TestScanVHDs 验证虚拟磁盘发现：递归收集、扩展名过滤、大小降序、不可读根目录跳过。
// 跨平台逻辑（非 Windows 宿主可直接运行；Windows 专属根目录计算见 slim_windows.go）。
func TestScanVHDs(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "distroA"), "ext4.vhdx", 1<<30)
	writeFile(t, filepath.Join(root, "nested", "deep"), "docker_data.vhd", 512<<20)
	writeFile(t, filepath.Join(root, "nested", "deep"), "notes.txt", 10)
	writeFile(t, filepath.Join(root, "upper"), "page.vhdx", 256<<20)
	writeFile(t, filepath.Join(root, "upper"), "swap.vhdx", 256<<20) // 同大小：路径升序兜底

	got := scanVHDs([]string{root})
	if len(got) != 4 {
		t.Fatalf("found %d disks, want 4: %+v", len(got), got)
	}
	if got[0].SizeBytes != 1<<30 {
		t.Errorf("first disk size = %d, want 1 GiB", got[0].SizeBytes)
	}
	// 同大小磁盘按路径升序，page.vhdx 排在 swap.vhdx 前。
	if got[2].Path > got[3].Path {
		t.Errorf("ties not sorted by path: %q before %q", got[2].Path, got[3].Path)
	}
	for _, d := range got {
		if filepath.Base(d.Path) == "notes.txt" {
			t.Error("non-vhd file collected")
		}
	}
}

func TestScanVHDsSkipsUnreadable(t *testing.T) {
	got := scanVHDs([]string{filepath.Join(t.TempDir(), "missing")})
	if len(got) != 0 {
		t.Fatalf("missing root should yield nothing, got %+v", got)
	}
}

func writeFile(t *testing.T, dir, name string, size int64) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := f.Truncate(size); err != nil {
		t.Fatal(err)
	}
}
