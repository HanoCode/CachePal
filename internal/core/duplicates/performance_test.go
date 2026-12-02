package duplicates

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSampleCollisionStillSplitsFullHashes(t *testing.T) {
	root := t.TempDir()
	for i, name := range []string{"a1", "a2", "b1", "b2"} {
		data := make([]byte, 256<<10)
		if i >= 2 {
			data[64<<10] = 1
		}
		if err := os.WriteFile(filepath.Join(root, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	report, err := NewWithCache(nil).Scan(context.Background(), []string{root}, 1, Exclusions{}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Groups) != 2 {
		t.Fatalf("采样碰撞被误合并: %d 组", len(report.Groups))
	}
	for _, g := range report.Groups {
		if len(g.Members) != 2 {
			t.Fatalf("错误成员数: %d", len(g.Members))
		}
	}
}

func TestHashProgressIsThrottled(t *testing.T) {
	root := t.TempDir()
	for i := 0; i < 80; i++ {
		path := filepath.Join(root, time.Unix(int64(i), 0).Format("150405"))
		if err := os.WriteFile(path, make([]byte, 1024), 0600); err != nil {
			t.Fatal(err)
		}
	}
	calls := 0
	start := time.Now()
	_, err := NewWithCache(nil).Scan(context.Background(), []string{root}, 1, Exclusions{}, nil, func(Progress) { calls++ })
	if err != nil {
		t.Fatal(err)
	}
	maxCalls := int(time.Since(start)/progressInterval) + 5
	if calls > maxCalls {
		t.Fatalf("进度未节流: %d > %d", calls, maxCalls)
	}
}
