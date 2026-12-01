package services

import "testing"

func TestScanProgressRunGuard(t *testing.T) {
	var ts TaskService
	if ts.ScanProgress().Active {
		t.Fatal("idle service must not report an active scan")
	}

	run1 := ts.beginScanProgress()
	ts.updateScanProgress(run1, 3, 12)
	got := ts.ScanProgress()
	if !got.Active || got.Done != 3 || got.Total != 12 {
		t.Fatalf("progress = %+v, want active 3/12", got)
	}

	run2 := ts.beginScanProgress()
	ts.endScanProgress(run1) // stale finish must not clear the newer run
	if !ts.ScanProgress().Active {
		t.Fatal("stale run cleared newer scan progress")
	}
	ts.updateScanProgress(run1, 9, 12) // stale tick must not overwrite
	if ts.ScanProgress().Done != 0 {
		t.Fatalf("stale tick changed newer run: %+v", ts.ScanProgress())
	}

	ts.updateScanProgress(run2, 12, 12)
	ts.endScanProgress(run2)
	if ts.ScanProgress().Active {
		t.Fatalf("progress still active after finish: %+v", ts.ScanProgress())
	}
}
