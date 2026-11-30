package scan

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// TestMeasurePathCountsHardLinkOnce 验证同一 inode 的多个硬链接只计一次大小与数量，
// 否则指向同一份数据的链接会被重复计入可回收空间。
func TestMeasurePathCountsHardLinkOnce(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("硬链接去重目前仅实现于 unix")
	}
	dir := t.TempDir()
	a := filepath.Join(dir, "a.bin")
	b := filepath.Join(dir, "b.bin")
	if err := os.WriteFile(a, make([]byte, 4096), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(a, b); err != nil {
		t.Fatalf("os.Link: %v", err)
	}
	size, count := measurePath(dir)
	if size != 4096 {
		t.Errorf("size = %d, want 4096（硬链接不应重复计数）", size)
	}
	// 根目录 1 + 文件 1
	if count != 2 {
		t.Errorf("count = %d, want 2", count)
	}
}

// TestMeasurePathIndependentFilesStillSum 确认互不相关的普通文件仍按实际大小累加。
func TestMeasurePathIndependentFilesStillSum(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"x.bin", "y.bin"} {
		if err := os.WriteFile(filepath.Join(dir, n), make([]byte, 1000), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	size, _ := measurePath(dir)
	if size != 2000 {
		t.Errorf("size = %d, want 2000", size)
	}
}
