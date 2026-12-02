package services

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/HanoCode/CachePal/internal/core/scan"
)

// ScanTrendDTO is a persistent per-source measurement used for growth ranking.
// It is read-only: recording a snapshot never deletes or modifies anything.
type ScanTrendDTO struct {
	At      string           `json:"at"`
	Sources []TrendSourceDTO `json:"sources"`
	// Dirs holds directory-level measurements (>=1MB) for growth ranking.
	// Absent in legacy snapshots — readers must treat nil as "no data".
	Dirs []TrendDirDTO `json:"dirs,omitempty"`
}

// TrendDirDTO is one directory's measured size at scan time.
type TrendDirDTO struct {
	Path  string `json:"path"`
	Bytes int64  `json:"bytes"`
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

// DirGrowthDTO is the delta for one directory between two snapshots.
type DirGrowthDTO struct {
	Path       string `json:"path"`
	DeltaBytes int64  `json:"deltaBytes"`
	WindowDays int    `json:"windowDays"`
	Stale      bool   `json:"stale"` // path missing from the latest snapshot
}

// TrendResultDTO is the dashboard payload.
type TrendResultDTO struct {
	Enabled     bool           `json:"enabled"`
	Snapshots   []ScanTrendDTO `json:"snapshots"`
	Growth7     []GrowthDTO    `json:"growth7"`
	Growth30    []GrowthDTO    `json:"growth30"`
	DirGrowth7  []DirGrowthDTO `json:"dirGrowth7"`
	DirGrowth30 []DirGrowthDTO `json:"dirGrowth30"`
	APFS        APFSDTO        `json:"apfs"`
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
	// 目录级测量：同一路径可能被多条规则覆盖，去重取最大值（不重复累加）。
	dirs := map[string]int64{}
	for _, s := range summary.Sources {
		snap.Sources = append(snap.Sources, TrendSourceDTO{
			ID: s.ID, Category: string(s.Category), Bytes: sourceBytesGo(s), Items: len(s.Items),
		})
		for _, it := range s.Items {
			for _, ps := range it.PathSizes {
				if ps.Bytes < scan.PathSizeMinBytes {
					continue
				}
				if ps.Bytes > dirs[ps.Path] {
					dirs[ps.Path] = ps.Bytes
				}
			}
		}
	}
	for path, bytes := range dirs {
		snap.Dirs = append(snap.Dirs, TrendDirDTO{Path: path, Bytes: bytes})
	}
	sort.Slice(snap.Dirs, func(i, j int) bool { return snap.Dirs[i].Path < snap.Dirs[j].Path })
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
	out.DirGrowth7 = growthBetweenDirs(snaps, latest, 7*24*time.Hour, now)
	out.DirGrowth30 = growthBetweenDirs(snaps, latest, 30*24*time.Hour, now)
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

// growthBetweenDirs compares the latest snapshot's directory sizes against
// the newest one at least `window` old. Legacy snapshots without dirs are
// skipped as a baseline: treating "no dirs" as zero would report every
// directory as brand-new and produce a misleading growth spike.
func growthBetweenDirs(snaps []ScanTrendDTO, latest ScanTrendDTO, window time.Duration, now time.Time) []DirGrowthDTO {
	var base *ScanTrendDTO
	for i := len(snaps) - 2; i >= 0; i-- {
		if len(snaps[i].Dirs) == 0 {
			continue
		}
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
		// 回退到最早的含 dirs 历史快照（排除 latest 自身）。
		for i := 0; i < len(snaps)-1; i++ {
			if len(snaps[i].Dirs) > 0 {
				base = &snaps[i]
				break
			}
		}
	}
	if base == nil || len(latest.Dirs) == 0 {
		return []DirGrowthDTO{}
	}

	latestByPath := make(map[string]int64, len(latest.Dirs))
	for _, d := range latest.Dirs {
		latestByPath[d.Path] = d.Bytes
	}
	baseByPath := make(map[string]int64, len(base.Dirs))
	for _, d := range base.Dirs {
		baseByPath[d.Path] = d.Bytes
	}
	out := make([]DirGrowthDTO, 0, len(latestByPath))
	for path, cur := range latestByPath {
		prev := baseByPath[path]
		out = append(out, DirGrowthDTO{
			Path: path, DeltaBytes: cur - prev,
			WindowDays: int(window.Hours() / 24),
		})
	}
	for path, prev := range baseByPath {
		if _, ok := latestByPath[path]; !ok {
			out = append(out, DirGrowthDTO{
				Path: path, DeltaBytes: -prev,
				WindowDays: int(window.Hours() / 24), Stale: true,
			})
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].DeltaBytes > out[b].DeltaBytes })
	return out
}
