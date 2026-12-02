package largefiles

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestScanSameFilesystemKeepsSameDevice(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "sub")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	writeLarge := func(path string, size int64) {
		t.Helper()
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.Truncate(size); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	writeLarge(filepath.Join(dir, "root.bin"), CandidateFloorBytes)
	writeLarge(filepath.Join(sub, "sub.bin"), CandidateFloorBytes)

	scanner := New()
	res, err := scanner.Scan(context.Background(), []string{dir}, CandidateFloorBytes,
		Exclusions{SameFilesystem: true}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.TotalCount != 2 {
		t.Fatalf("同设备目录应保留 2 个候选，得到 %d", res.TotalCount)
	}
}
