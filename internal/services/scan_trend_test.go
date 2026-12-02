package services

import (
	"testing"
	"time"
)

func TestGrowthBetweenRanksAndMarksStale(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	old := now.Add(-40 * 24 * time.Hour).Format(time.RFC3339)
	mid := now.Add(-20 * 24 * time.Hour).Format(time.RFC3339)
	latest := now.Format(time.RFC3339)
	snaps := []ScanTrendDTO{
		{At: old, Sources: []TrendSourceDTO{
			{ID: "a", Category: "devtool", Bytes: 100},
			{ID: "b", Category: "agent", Bytes: 500},
			{ID: "gone", Category: "browser", Bytes: 900},
		}},
		{At: mid, Sources: []TrendSourceDTO{
			{ID: "a", Category: "devtool", Bytes: 300},
			{ID: "b", Category: "agent", Bytes: 100},
			{ID: "gone", Category: "browser", Bytes: 900},
		}},
		{At: latest, Sources: []TrendSourceDTO{
			{ID: "a", Category: "devtool", Bytes: 1000},
			{ID: "b", Category: "agent", Bytes: 50},
		}},
	}
	out := growthBetween(snaps, snaps[2], 30*24*time.Hour, now)
	if len(out) != 3 {
		t.Fatalf("want 3 growth rows, got %d: %+v", len(out), out)
	}
	// Sorted descending by delta: a=+900, b=-450, gone=-900 (stale).
	if out[0].ID != "a" || out[0].DeltaBytes != 900 {
		t.Errorf("top growth wrong: %+v", out[0])
	}
	stale := out[2]
	if stale.ID != "gone" || !stale.Stale || stale.DeltaBytes != -900 {
		t.Errorf("stale rule marking wrong: %+v", stale)
	}
}

func TestGrowthBetweenNoHistory(t *testing.T) {
	now := time.Now()
	snap := ScanTrendDTO{At: now.Format(time.RFC3339)}
	if got := growthBetween([]ScanTrendDTO{snap}, snap, 7*24*time.Hour, now); len(got) != 0 {
		t.Errorf("single snapshot should yield no growth: %+v", got)
	}
}

func TestGrowthBetweenDirsRanksAndMarksStale(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	old := now.Add(-40 * 24 * time.Hour).Format(time.RFC3339)
	latest := now.Format(time.RFC3339)
	snaps := []ScanTrendDTO{
		{At: old, Dirs: []TrendDirDTO{
			{Path: "/p/node_modules", Bytes: 1000},
			{Path: "/p/target", Bytes: 500},
			{Path: "/p/gone", Bytes: 900},
		}},
		{At: latest, Dirs: []TrendDirDTO{
			{Path: "/p/node_modules", Bytes: 3500},
			{Path: "/p/target", Bytes: 200},
		}},
	}
	out := growthBetweenDirs(snaps, snaps[1], 30*24*time.Hour, now)
	if len(out) != 3 {
		t.Fatalf("want 3 dir growth rows, got %d: %+v", len(out), out)
	}
	if out[0].Path != "/p/node_modules" || out[0].DeltaBytes != 2500 {
		t.Errorf("top dir growth wrong: %+v", out[0])
	}
	stale := out[2]
	if stale.Path != "/p/gone" || !stale.Stale || stale.DeltaBytes != -900 {
		t.Errorf("stale dir marking wrong: %+v", stale)
	}
}

func TestGrowthBetweenDirsSkipsLegacySnapshots(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	// 旧快照没有 dirs：不得当作 0 基线，否则全部目录被误报为新增。
	legacy := now.Add(-40 * 24 * time.Hour).Format(time.RFC3339)
	latest := now.Format(time.RFC3339)
	snaps := []ScanTrendDTO{
		{At: legacy, Sources: []TrendSourceDTO{{ID: "a", Bytes: 100}}},
		{At: latest, Dirs: []TrendDirDTO{{Path: "/p/node_modules", Bytes: 5000}}},
	}
	if got := growthBetweenDirs(snaps, snaps[1], 30*24*time.Hour, now); len(got) != 0 {
		t.Errorf("legacy baseline should be skipped: %+v", got)
	}
}
