package attribution

import (
	"testing"

	"github.com/HanoCode/CachePal/internal/core/rule"
	"github.com/HanoCode/CachePal/internal/core/scan"
	"github.com/HanoCode/CachePal/internal/core/space"
)

func TestBuildSplitsSegments(t *testing.T) {
	cands := []scan.Candidate{
		{RuleID: "a", Risk: rule.RiskSafe, Category: "agent", SizeBytes: 10 << 30},
		{RuleID: "b", Risk: rule.RiskConfirm, Category: "devenv", SizeBytes: 2 << 30},
		{RuleID: "c", Risk: rule.RiskMeasureOnly, Category: "agent", SizeBytes: 5 << 30},
		{RuleID: "d", Risk: rule.RiskProtected, Category: "agent", SizeBytes: 1 << 30},
	}
	vol := space.Usage{Path: "/", Total: 500 << 30, Used: 400 << 30, Free: 100 << 30}

	r := Build(vol, true, cands)

	if r.Attributed != 18<<30 {
		t.Fatalf("attributed = %d, want 18GiB", r.Attributed)
	}
	if r.Reclaimable != 12<<30 {
		t.Fatalf("reclaimable = %d, want 12GiB (safe + confirm)", r.Reclaimable)
	}
	if r.Locked != 6<<30 {
		t.Fatalf("locked = %d, want 6GiB (measure_only + protected)", r.Locked)
	}
	if r.Unattributed != 382<<30 {
		t.Fatalf("unattributed = %d, want 382GiB", r.Unattributed)
	}
	if r.ByRisk[string(rule.RiskSafe)] != 10<<30 {
		t.Fatalf("byRisk[safe] = %d", r.ByRisk[string(rule.RiskSafe)])
	}
	if r.ByCategory["agent"] != 16<<30 {
		t.Fatalf("byCategory[agent] = %d", r.ByCategory["agent"])
	}
	if len(r.Segments) != 3 {
		t.Fatalf("segments = %d, want 3", len(r.Segments))
	}
	// 段顺序固定：可清理 → 受保护 → 未归因。
	if r.Segments[0].Key != "reclaimable" || r.Segments[2].Key != "unattributed" {
		t.Fatalf("segment order = %v", r.Segments)
	}
}

func TestBuildWithoutVolume(t *testing.T) {
	cands := []scan.Candidate{{RuleID: "a", Risk: rule.RiskSafe, SizeBytes: 1 << 30}}
	r := Build(space.Usage{}, false, cands)

	if r.VolumeKnown {
		t.Fatal("VolumeKnown must be false")
	}
	if r.Unattributed != 0 {
		t.Fatalf("unattributed = %d, want 0 without a denominator", r.Unattributed)
	}
	if r.Note == "" {
		t.Fatal("missing volume must be explained, not silently reported as 0")
	}
	if len(r.Segments) != 2 {
		t.Fatalf("segments = %d, want 2 without volume", len(r.Segments))
	}
}

// 扫描期间文件被删会让 attributed 超过 used，覆盖率必须夹到 1 且未归因归零。
func TestBuildClampsOverAttribution(t *testing.T) {
	cands := []scan.Candidate{{RuleID: "a", Risk: rule.RiskSafe, SizeBytes: 20 << 30}}
	vol := space.Usage{Total: 100 << 30, Used: 10 << 30, Free: 90 << 30}

	r := Build(vol, true, cands)
	if r.Unattributed != 0 {
		t.Fatalf("unattributed = %d, want 0", r.Unattributed)
	}
	if r.Coverage != 1 {
		t.Fatalf("coverage = %v, want clamped to 1", r.Coverage)
	}
}

func TestBuildEmpty(t *testing.T) {
	r := Build(space.Usage{Total: 100 << 30, Used: 40 << 30}, true, nil)
	if r.Attributed != 0 || r.Reclaimable != 0 {
		t.Fatalf("empty scan must report zero attribution: %+v", r)
	}
	if r.Unattributed != 40<<30 {
		t.Fatalf("unattributed = %d, want full used space", r.Unattributed)
	}
}
