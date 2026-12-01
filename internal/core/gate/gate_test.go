package gate

import (
	"testing"
	"time"
)

func TestDisabledAlwaysAllows(t *testing.T) {
	r := Check(StageScan, Config{Enabled: false, MinFreeGBScan: 100000, MaxLoad: 0.0001})
	if r.Decision != Allow {
		t.Fatalf("disabled gate must allow, got %s", r.Decision)
	}
}

func TestReasonsAreStructured(t *testing.T) {
	// A huge threshold must block on real hardware and carry a reason.
	r := Check(StageClean, Config{Enabled: true, MinFreeGBClean: 1 << 30})
	if r.Decision != Block {
		t.Fatalf("huge free-space threshold should block, got %+v", r)
	}
	if len(r.Reasons) == 0 {
		t.Fatal("blocking decision must include a reason")
	}
}

func TestIntervalClamped(t *testing.T) {
	if got := Interval(10); got != time.Second {
		t.Fatalf("Interval(10) = %v, want 1s", got)
	}
	if got := Interval(250); got != 250*time.Millisecond {
		t.Fatalf("Interval(250) = %v, want 250ms", got)
	}
}
