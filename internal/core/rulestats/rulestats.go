// Package rulestats persists local, aggregate per-rule scan observations.
//
// It answers "which rules actually pay for their keep?" without sending any
// data off the machine and without changing cleanup decisions. A scan counts
// once per eligible rule; a hit means the rule produced measurable content in
// that scan, even if the UI later hid it behind a size/recency filter.
package rulestats

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"time"

	"github.com/HanoCode/CachePal/internal/core/rule"
	"github.com/HanoCode/CachePal/internal/core/state"
)

// Hit is one rule's raw measurement in a single scan.
type Hit struct {
	Name  string
	Bytes int64
	Items int
}

// RuleStat is the aggregate for one rule. HitRate is Hits/Scans, computed in
// core so every caller shows the same number.
type RuleStat struct {
	RuleID    string  `json:"ruleId"`
	Name      string  `json:"name,omitempty"`
	Scans     int     `json:"scans"`
	Hits      int     `json:"hits"`
	HitRate   float64 `json:"hitRate"`
	Bytes     int64   `json:"bytes"`
	Items     int     `json:"items"`
	LastBytes int64   `json:"lastBytes"`
	LastHitAt string  `json:"lastHitAt,omitempty"`
}

// Report is the full local ledger. TotalScans is the highest per-rule scan
// count, i.e. roughly how many eligible scans have been recorded.
type Report struct {
	GeneratedAt string     `json:"generatedAt"`
	TotalScans  int        `json:"totalScans"`
	Rules       []RuleStat `json:"rules"`
}

const statsFile = "rule-stats.json"

// Path returns the stats file path. Empty means "not persistable".
func Path() string {
	dir := state.Dir()
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, statsFile)
}

// Load returns a non-nil report. Missing or corrupt files are treated as an
// empty baseline rather than an error: stats must never block a scan.
func Load() *Report {
	out := &Report{Rules: []RuleStat{}}
	path := Path()
	if path == "" {
		return out
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	var rep Report
	if err := json.Unmarshal(raw, &rep); err != nil {
		return out
	}
	if rep.Rules == nil {
		rep.Rules = []RuleStat{}
	}
	recalculate(&rep)
	return &rep
}

// EligibleIDs lists explicit rules actually considered by a scan on this
// platform. Generic cache roots are intentionally excluded: they are not
// user-visible rules and have no stable rule ID.
func EligibleIDs(reg *rule.Registry) []string {
	if reg == nil {
		return nil
	}
	out := make([]string, 0, len(reg.Rules))
	seen := make(map[string]bool, len(reg.Rules))
	for i := range reg.Rules {
		r := &reg.Rules[i]
		if !r.AppliesToPlatform(runtime.GOOS) || r.ID == "" || seen[r.ID] {
			continue
		}
		seen[r.ID] = true
		out = append(out, r.ID)
	}
	sort.Strings(out)
	return out
}

// Record folds one scan into the aggregate ledger. Unknown IDs in hits are
// ignored: only rules that were actually eligible can accumulate hits.
func Record(at time.Time, eligibleIDs []string, hits map[string]Hit) error {
	rep := Load()
	stamp := at.UTC().Format(time.RFC3339)
	rep.GeneratedAt = stamp

	index := make(map[string]int, len(rep.Rules))
	for i := range rep.Rules {
		index[rep.Rules[i].RuleID] = i
	}
	seen := make(map[string]bool, len(eligibleIDs))
	for _, id := range eligibleIDs {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		i, ok := index[id]
		if !ok {
			rep.Rules = append(rep.Rules, RuleStat{RuleID: id})
			i = len(rep.Rules) - 1
			index[id] = i
		}
		st := &rep.Rules[i]
		st.Scans++
		if h, ok := hits[id]; ok && (h.Bytes > 0 || h.Items > 0) {
			st.Hits++
			st.Bytes += h.Bytes
			st.Items += h.Items
			st.LastBytes = h.Bytes
			st.LastHitAt = stamp
			if h.Name != "" {
				st.Name = h.Name
			}
		}
	}
	recalculate(rep)
	return Save(rep)
}

// Save atomically writes the report.
func Save(rep *Report) error {
	path := Path()
	if path == "" {
		return fmt.Errorf("rule stats path unavailable")
	}
	raw, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func recalculate(rep *Report) {
	if rep == nil {
		return
	}
	maxScans := 0
	for i := range rep.Rules {
		st := &rep.Rules[i]
		st.HitRate = 0
		if st.Scans > 0 {
			st.HitRate = float64(st.Hits) / float64(st.Scans)
		}
		if st.Scans > maxScans {
			maxScans = st.Scans
		}
	}
	rep.TotalScans = maxScans
	sort.Slice(rep.Rules, func(i, j int) bool { return rep.Rules[i].RuleID < rep.Rules[j].RuleID })
}
