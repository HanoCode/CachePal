package rulestats

import (
	"math"
	"runtime"
	"testing"
	"time"

	"github.com/HanoCode/CachePal/internal/core/rule"
)

func TestRecordAccumulatesOnlyEligibleRules(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	at := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	if err := Record(at, []string{"a", "b", "c"}, map[string]Hit{
		"a":     {Name: "Rule A", Bytes: 100, Items: 2},
		"ghost": {Bytes: 999}, // not eligible: must be ignored
	}); err != nil {
		t.Fatal(err)
	}
	rep := Load()
	if rep.TotalScans != 1 || len(rep.Rules) != 3 {
		t.Fatalf("report=%+v", rep)
	}
	byID := map[string]RuleStat{}
	for _, st := range rep.Rules {
		byID[st.RuleID] = st
	}
	if _, ok := byID["ghost"]; ok {
		t.Fatal("non-eligible rule must not be recorded")
	}
	if byID["a"].Hits != 1 || math.Abs(byID["a"].HitRate-1) > 1e-9 || byID["a"].Bytes != 100 {
		t.Fatalf("rule a=%+v", byID["a"])
	}
	if byID["b"].Hits != 0 || byID["b"].HitRate != 0 {
		t.Fatalf("rule b=%+v", byID["b"])
	}

	if err := Record(at.Add(time.Hour), []string{"a", "b"}, map[string]Hit{
		"b": {Name: "Rule B", Bytes: 40, Items: 1},
	}); err != nil {
		t.Fatal(err)
	}
	rep = Load()
	byID = map[string]RuleStat{}
	for _, st := range rep.Rules {
		byID[st.RuleID] = st
	}
	if byID["a"].Scans != 2 || byID["a"].Hits != 1 || math.Abs(byID["a"].HitRate-0.5) > 1e-9 {
		t.Fatalf("rule a after second scan=%+v", byID["a"])
	}
	if byID["b"].Scans != 2 || byID["b"].Hits != 1 || math.Abs(byID["b"].HitRate-0.5) > 1e-9 {
		t.Fatalf("rule b after second scan=%+v", byID["b"])
	}
	if byID["b"].LastHitAt == "" || byID["b"].LastBytes != 40 {
		t.Fatalf("last hit not stored: %+v", byID["b"])
	}
}

func TestEligibleIDsFiltersPlatform(t *testing.T) {
	other := "darwin"
	if runtime.GOOS == other {
		other = "windows"
	}
	reg := &rule.Registry{Rules: []rule.Rule{
		{ID: "all", Name: "All"},
		{ID: "other", Name: "Other", Platforms: []string{other}},
		{ID: "dup", Name: "Dup"},
		{ID: "dup", Name: "Dup again"},
	}}
	got := EligibleIDs(reg)
	want := []string{"all", "dup"}
	if len(got) != len(want) {
		t.Fatalf("eligible=%v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("eligible=%v, want %v", got, want)
		}
	}
}
