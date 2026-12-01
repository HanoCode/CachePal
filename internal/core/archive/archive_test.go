package archive

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSelectAgeInactivityCount(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	days := func(n int) time.Time { return now.Add(-time.Duration(n) * 24 * time.Hour) }

	sessions := []Session{
		{Path: "/c/recent.jsonl", Agent: "claude", CreatedAt: days(2), ModTime: days(1)},    // recency guard
		{Path: "/c/old.jsonl", Agent: "claude", CreatedAt: days(35), ModTime: days(10)},     // age>30 AND inactive>7
		{Path: "/x/young.jsonl", Agent: "codex", CreatedAt: days(10), ModTime: days(10)},    // age 10 < codex 14
		{Path: "/x/inactive.jsonl", Agent: "codex", CreatedAt: days(20), ModTime: days(10)}, // age>14 AND inactive>7
		{Path: "/x/fresh.jsonl", Agent: "codex", CreatedAt: days(3), ModTime: days(2)},      // recency guard
	}
	dec := Select(sessions, DefaultRetention(), DefaultPerAgent(), now)

	want := map[string]bool{
		"/c/recent.jsonl":   false,
		"/c/old.jsonl":      true,
		"/x/young.jsonl":    false,
		"/x/inactive.jsonl": true,
		"/x/fresh.jsonl":    false,
	}
	for _, d := range dec {
		if d.Archive != want[d.Session.Path] {
			t.Errorf("%s: archive=%v want=%v (%s)", d.Session.Path, d.Archive, want[d.Session.Path], d.Reason)
		}
	}
}

func TestSelectPerAgentOverride(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	// 20 days old: exceeds codex(14) but within claude(30).
	sessions := []Session{
		{Path: "/c/mid.jsonl", Agent: "claude", CreatedAt: now.Add(-20 * 24 * time.Hour), ModTime: now.Add(-20 * 24 * time.Hour)},
		{Path: "/x/mid.jsonl", Agent: "codex", CreatedAt: now.Add(-20 * 24 * time.Hour), ModTime: now.Add(-20 * 24 * time.Hour)},
	}
	dec := Select(sessions, DefaultRetention(), DefaultPerAgent(), now)
	if dec[0].Archive {
		t.Errorf("claude 20d should be kept: %s", dec[0].Reason)
	}
	if !dec[1].Archive {
		t.Errorf("codex 20d should be archived: %s", dec[1].Reason)
	}
}

func TestSelectCountOldestExcess(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	r := Retention{MaxAgeDays: 1000, MaxInactivityDays: 1000, MaxSessionsPerAgent: 2}
	pa := PerAgent{}
	var sessions []Session
	for i, age := range []int{5, 4, 3, 2} {
		sessions = append(sessions, Session{
			Path:      filepath.Join("/s", string(rune('a'+i))+".jsonl"),
			Agent:     "claude",
			CreatedAt: now.Add(-time.Duration(age) * 24 * time.Hour),
			ModTime:   now.Add(-time.Duration(age) * 24 * time.Hour),
		})
	}
	dec := Select(sessions, r, pa, now)
	archived := map[string]bool{}
	for _, d := range dec {
		if d.Archive {
			archived[d.Session.Path] = true
		}
	}
	// 4 sessions, keep 2 newest (2d,3d)... but recency guard keeps 2d; 3d is 72h>24h.
	// Count rule archives oldest 2: 5d (a) and 4d (b).
	if !archived[filepath.Join("/s", "a.jsonl")] || !archived[filepath.Join("/s", "b.jsonl")] {
		t.Errorf("oldest two should be archived: %+v", archived)
	}
}

func TestArchiveRoundTripAndNoOverwrite(t *testing.T) {
	tmp := t.TempDir()
	src := filepath.Join(tmp, "session.jsonl")
	payload := "line1\nline2\n" + string(make([]byte, 1024))
	if err := os.WriteFile(src, []byte(payload), 0o644); err != nil {
		t.Fatal(err)
	}
	dst := ArchivePath(filepath.Join(tmp, "cold"), "claude", time.Date(2026, 11, 15, 0, 0, 0, 0, time.UTC), src)
	if dst == "" {
		t.Fatal("empty archive path")
	}

	n, err := Archive(src, dst)
	if err != nil {
		t.Fatalf("Archive: %v", err)
	}
	if n != int64(len(payload)) {
		t.Errorf("compressed %d bytes, want %d", n, len(payload))
	}
	if err := Verify(dst); err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if _, err := os.Stat(src); err != nil {
		t.Errorf("original was removed: %v", err)
	}
	if _, err := Archive(src, dst); err == nil {
		t.Error("second Archive should refuse to overwrite existing archive")
	}
}
