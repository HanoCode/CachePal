package services

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// ScanTrendDTO is a persistent per-source measurement used for growth ranking.
// It is read-only: recording a snapshot never deletes or modifies anything.
type ScanTrendDTO struct {
	At      string           `json:"at"`
	Sources []TrendSourceDTO `json:"sources"`
}

// TrendSourceDTO is one source's size at scan time.
type TrendSourceDTO struct {
	ID       string `json:"id"`
	Category string `json:"category"`
	Bytes    int64  `json:"bytes"`
	Items    int    `json:"items"`
}

// GrowthDTO is the delta for one source between two snapshots.
type GrowthDTO struct {
	ID         string `json:"id"`
	Category   string `json:"category"`
	DeltaBytes int64  `json:"deltaBytes"`
	WindowDays int    `json:"windowDays"`
	Stale      bool   `json:"stale"` // rule no longer appears in the latest scan
	Label      string `json:"label"`
}

// TrendResultDTO is the dashboard payload.
type TrendResultDTO struct {
	Enabled   bool           `json:"enabled"`
	Snapshots []ScanTrendDTO `json:"snapshots"`
	Growth7   []GrowthDTO    `json:"growth7"`
	Growth30  []GrowthDTO    `json:"growth30"`
	APFS      APFSDTO        `json:"apfs"`
}

// APFSDTO reports local APFS snapshots so the UI can warn that reclaimable
// space may be overstated. Non-darwin platforms return Supported=false.
type APFSDTO struct {
	Supported bool     `json:"supported"`
	Count     int      `json:"count"`
	Snapshots []string `json:"snapshots"`
	Hint      string   `json:"hint"`
}

const scanTrendFile = "scan-trends.json"

func scanTrendPath() string {
	if cfgDir, err := os.UserConfigDir(); err == nil && cfgDir != "" {
		return filepath.Join(cfgDir, "CachePal", scanTrendFile)
	}
	if home := homeDir(); home != "" {
		return filepath.Join(home, ".cachepal", scanTrendFile)
	}
	return ""
}

func loadTrends() []ScanTrendDTO {
	path := scanTrendPath()
	if path == "" {
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var list []ScanTrendDTO
	if err := json.Unmarshal(raw, &list); err != nil {
		log.Println("load scan trends:", err)
		return nil
	}
	return list
}

// recordTrend appends one snapshot when the feature is enabled.
func (t *TaskService) recordTrend(summary SummaryDTO, started time.Time) {
	st := t.settings()
	if st == nil || !st.ScanTrendEnabled {
		return
	}
	path := scanTrendPath()
	if path == "" {
		return
	}
	snap := ScanTrendDTO{At: started.Format(time.RFC3339), Sources: []TrendSourceDTO{}}
	for _, s := range summary.Sources {
		snap.Sources = append(snap.Sources, TrendSourceDTO{
			ID: s.ID, Category: string(s.Category), Bytes: sourceBytesGo(s), Items: len(s.Items),
		})
	}
	list := append(loadTrends(), snap)
	// Keep ~90 days of daily snapshots; a no-op for low-frequency scans.
	if len(list) > 90 {
		list = list[len(list)-90:]
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		log.Println("save scan trends:", err)
		return
	}
	raw, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		log.Println("save scan trends:", err)
		return
	}
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		log.Println("save scan trends:", err)
	}
}

// sourceBytesGo mirrors the frontend sourceBytes: sum of item bytes.
func sourceBytesGo(s SourceDTO) int64 {
	var total int64
	for _, i := range s.Items {
		total += i.SizeBytes
	}
	return total
}

// ScanTrend returns growth rankings over 7/30 days plus APFS snapshot status.
// Read-only and default-off: the UI calls this only when the setting is on.
func (t *TaskService) ScanTrend() TrendResultDTO {
	st := t.settings()
	out := TrendResultDTO{Enabled: st != nil && st.ScanTrendEnabled, APFS: detectAPFS()}
	if !out.Enabled {
		return out
	}
	snaps := loadTrends()
	out.Snapshots = snaps
	if len(snaps) == 0 {
		return out
	}
	latest := snaps[len(snaps)-1]
	now := time.Now()
	out.Growth7 = growthBetween(snaps, latest, 7*24*time.Hour, now)
	out.Growth30 = growthBetween(snaps, latest, 30*24*time.Hour, now)
	return out
}

// growthBetween compares the latest snapshot against the newest one at least
// window old. Sources present only in the latest are marked stale=false with
// full delta; sources missing from latest are stale=true with negative delta.
func growthBetween(snaps []ScanTrendDTO, latest ScanTrendDTO, window time.Duration, now time.Time) []GrowthDTO {
	var base *ScanTrendDTO
	for i := len(snaps) - 2; i >= 0; i-- {
		at, err := time.Parse(time.RFC3339, snaps[i].At)
		if err != nil {
			continue
		}
		if now.Sub(at) >= window {
			base = &snaps[i]
			break
		}
	}
	if base == nil && len(snaps) >= 2 {
		base = &snaps[0]
	}
	if base == nil {
		return []GrowthDTO{}
	}
	latestByID := map[string]TrendSourceDTO{}
	for _, s := range latest.Sources {
		latestByID[s.ID] = s
	}
	baseByID := map[string]TrendSourceDTO{}
	for _, s := range base.Sources {
		baseByID[s.ID] = s
	}
	out := []GrowthDTO{}
	for id, cur := range latestByID {
		prev, ok := baseByID[id]
		if !ok {
			prev = TrendSourceDTO{ID: id, Category: cur.Category}
		}
		out = append(out, GrowthDTO{
			ID: id, Category: cur.Category, DeltaBytes: cur.Bytes - prev.Bytes,
			WindowDays: int(window.Hours() / 24), Label: id,
		})
	}
	for id, prev := range baseByID {
		if _, ok := latestByID[id]; !ok {
			out = append(out, GrowthDTO{
				ID: id, Category: prev.Category, DeltaBytes: -prev.Bytes,
				WindowDays: int(window.Hours() / 24), Stale: true, Label: id,
			})
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].DeltaBytes > out[b].DeltaBytes })
	return out
}
