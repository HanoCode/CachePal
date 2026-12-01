package services

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"time"
)

// scanHistoryFile 保存最近若干次扫描的记录，路径与 settings.json 同目录。
// 每次成功扫描（手动或定时）都追加一条，条数上限由设置 scanHistoryCount 控制。
const scanHistoryFile = "scan-history.json"

// defaultScanHistoryCount 是设置缺失时的默认记录条数。
const defaultScanHistoryCount = 5

// ScanHistoryDTO is one completed scan run for the History view's scan-history
// section. Sizes/counts come pre-computed from the summary — the frontend never
// re-stats the filesystem (DESIGN.md §1).
type ScanHistoryDTO struct {
	// StartedAt 是扫描开始时间，格式与清理历史一致（本地时间）。
	StartedAt string `json:"startedAt"`
	// DurationMs 是本次扫描耗时（毫秒），由后端计时。
	DurationMs int64 `json:"durationMs"`
	// SourceCount 是本次扫描到的来源（规则）数。
	SourceCount int `json:"sourceCount"`
	// ItemCount 是扫描到的可清理项总数。
	ItemCount int `json:"itemCount"`
	// ReclaimableBytes 是本次扫描报告的可回收空间。
	ReclaimableBytes int64 `json:"reclaimableBytes"`
}

// scanHistoryPath 解析持久化文件路径；没有可用配置目录时返回空串（不持久化）。
func scanHistoryPath() string {
	if cfgDir, err := os.UserConfigDir(); err == nil && cfgDir != "" {
		return filepath.Join(cfgDir, "CachePal", scanHistoryFile)
	}
	if home := homeDir(); home != "" {
		return filepath.Join(home, ".cachepal", scanHistoryFile)
	}
	return ""
}

// loadScanHistory 读取已保存的扫描记录（最新在前）。文件不存在或损坏时返回空。
func loadScanHistory() []ScanHistoryDTO {
	path := scanHistoryPath()
	if path == "" {
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var list []ScanHistoryDTO
	if err := json.Unmarshal(raw, &list); err != nil {
		log.Println("load scan history:", err)
		return nil
	}
	return list
}

// saveScanHistory 覆写持久化文件；写入失败只记录日志，不影响扫描流程。
func saveScanHistory(list []ScanHistoryDTO) {
	path := scanHistoryPath()
	if path == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		log.Println("save scan history:", err)
		return
	}
	raw, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		log.Println("save scan history:", err)
		return
	}
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		log.Println("save scan history:", err)
	}
}

// recordScanHistory 把一次成功扫描追加到历史最前，并按设置的条数上限裁剪。
// started 是扫描开始时间；上限为 0 表示不记录；设置缺失时使用默认值 5。
func (t *TaskService) recordScanHistory(summary SummaryDTO, started time.Time, elapsed time.Duration) {
	limit := defaultScanHistoryCount
	if st := t.settings(); st != nil && st.ScanHistoryCount >= 0 {
		limit = st.ScanHistoryCount
	}
	if limit == 0 {
		return
	}
	entry := ScanHistoryDTO{
		StartedAt:        started.Format("2006-01-02 15:04:05"),
		DurationMs:       elapsed.Milliseconds(),
		SourceCount:      len(summary.Sources),
		ReclaimableBytes: summary.ReclaimableBytes,
	}
	for _, src := range summary.Sources {
		entry.ItemCount += len(src.Items)
	}
	list := append([]ScanHistoryDTO{entry}, loadScanHistory()...)
	if len(list) > limit {
		list = list[:limit]
	}
	saveScanHistory(list)
}

// GetScanHistory returns the recent scan runs (most recent first) for the
// History view's scan-history section.
func (t *TaskService) GetScanHistory() []ScanHistoryDTO {
	return loadScanHistory()
}
