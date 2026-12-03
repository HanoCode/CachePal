package aicost

import "testing"

func TestCost(t *testing.T) {
	p := Price{Input: 3, Output: 15, CacheRead: 0.3, CacheWrite: 3.75}
	got := p.Cost(Tokens{Input: 1_000_000, Output: 1_000_000, CacheRead: 1_000_000, CacheWrite: 1_000_000})
	want := 3.0 + 15.0 + 0.3 + 3.75
	if diff := got - want; diff > 1e-9 || diff < -1e-9 {
		t.Fatalf("Cost = %v, want %v", got, want)
	}
}

func TestLookup(t *testing.T) {
	prices := Table(map[string]Price{
		"claude-sonnet-5-5": {Input: 3},
		"gpt-6":             {Input: 2},
	})
	cases := []struct {
		model string
		want  bool
	}{
		{"claude-sonnet-5-5", true},
		{"Claude-Sonnet-5-5", true},
		{"claude-sonnet-5-5[1m]", true},
		{"claude-sonnet-5-5-20260101", true},
		{"claude-opus-5-5", false},
		{"", false},
	}
	for _, c := range cases {
		if _, ok := Lookup(c.model, prices); ok != c.want {
			t.Errorf("Lookup(%q) ok = %v, want %v", c.model, ok, c.want)
		}
	}
}

func TestTokensAdd(t *testing.T) {
	var total Tokens
	total.Add(Tokens{Input: 1, Output: 2, CacheRead: 3, CacheWrite: 4})
	total.Add(Tokens{Input: 10, Output: 20, CacheRead: 30, CacheWrite: 40})
	if total.Total() != 110 {
		t.Fatalf("Total = %d, want 110", total.Total())
	}
	if total.Input != 11 || total.Output != 22 || total.CacheRead != 33 || total.CacheWrite != 44 {
		t.Fatalf("Add = %+v", total)
	}
}
