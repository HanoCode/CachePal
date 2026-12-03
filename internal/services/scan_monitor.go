// Package services 的扫描性能监控
package services

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// ScanPerformanceRecord 记录单次扫描的性能数据
type ScanPerformanceRecord struct {
	Timestamp     time.Time `json:"timestamp"`
	ScanType      string    `json:"scan_type"` // largefiles, diskanalysis, etc.
	Mode          string    `json:"mode"`      // full, quick, hybrid
	Roots         []string  `json:"roots"`
	MinBytes      int64     `json:"min_bytes"`
	FilesScanned  int64     `json:"files_scanned"`
	BytesScanned  int64     `json:"bytes_scanned"`
	FilesFound    int64     `json:"files_found"`
	BytesFound    int64     `json:"bytes_found"`
	DurationMs    int64     `json:"duration_ms"`
	MemoryUsageMB int       `json:"memory_usage_mb"`
	Success       bool      `json:"success"`
	Error         string    `json:"error,omitempty"`
}

// ScanMonitor 扫描性能监控器
type ScanMonitor struct {
	mu         sync.Mutex
	records    []ScanPerformanceRecord
	maxRecords int
	dataPath   string
}

// NewScanMonitor 创建扫描性能监控器
func NewScanMonitor(dataPath string) *ScanMonitor {
	return &ScanMonitor{
		records:    make([]ScanPerformanceRecord, 0),
		maxRecords: 1000,
		dataPath:   dataPath,
	}
}

// Record 记录一次扫描性能
func (m *ScanMonitor) Record(record ScanPerformanceRecord) {
	m.mu.Lock()
	defer m.mu.Unlock()

	record.Timestamp = time.Now()
	m.records = append(m.records, record)

	// 保持记录数量在限制内
	if len(m.records) > m.maxRecords {
		m.records = m.records[1:]
	}

	// 异步保存到文件
	go m.saveToFile()
}

// GetStats 获取扫描性能统计
func (m *ScanMonitor) GetStats(scanType string, days int) []ScanPerformanceRecord {
	m.mu.Lock()
	defer m.mu.Unlock()

	var filtered []ScanPerformanceRecord
	cutoff := time.Now().AddDate(0, 0, -days)

	for _, record := range m.records {
		if record.Timestamp.After(cutoff) &&
			(scanType == "" || record.ScanType == scanType) {
			filtered = append(filtered, record)
		}
	}

	return filtered
}

// GetAveragePerformance 获取平均性能数据
func (m *ScanMonitor) GetAveragePerformance(scanType string, days int) map[string]float64 {
	records := m.GetStats(scanType, days)
	if len(records) == 0 {
		return nil
	}

	var totalDuration, totalFiles, totalBytes int64
	var successCount int

	for _, record := range records {
		totalDuration += record.DurationMs
		totalFiles += record.FilesScanned
		totalBytes += record.BytesScanned
		if record.Success {
			successCount++
		}
	}

	count := len(records)
	return map[string]float64{
		"avg_duration_ms":    float64(totalDuration) / float64(count),
		"avg_files_per_scan": float64(totalFiles) / float64(count),
		"avg_bytes_per_scan": float64(totalBytes) / float64(count),
		"files_per_second":   float64(totalFiles*1000) / float64(totalDuration),
		"bytes_per_second":   float64(totalBytes*1000) / float64(totalDuration),
		"success_rate":       float64(successCount) / float64(count),
	}
}

// RecommendOptimization 基于历史数据推荐优化
func (m *ScanMonitor) RecommendOptimization(scanType string, roots []string, minBytes int64) map[string]interface{} {
	stats := m.GetAveragePerformance(scanType, 30)
	if stats == nil {
		return nil
	}

	recommendations := make(map[string]interface{})

	// 根据历史性能推荐扫描模式
	if scanType == "largefiles" {
		// 如果平均扫描文件数很多且速度较慢，推荐快速扫描
		if stats["avg_files_per_scan"] > 1000000 && stats["files_per_second"] < 50000 {
			recommendations["suggest_quick_scan"] = true
			recommendations["reason"] = "历史数据显示完整扫描较慢，建议尝试快速扫描"
		}

		// 如果阈值较大，可以调整候选集策略
		if minBytes > 500*1024*1024 {
			recommendations["suggest_higher_initial_threshold"] = true
			recommendations["recommended_threshold"] = minBytes
		}
	}

	// 基于历史成功率推荐
	if stats["success_rate"] < 0.9 {
		recommendations["suggest_retry_with_smaller_scope"] = true
		recommendations["reason"] = "历史扫描成功率较低，建议缩小扫描范围"
	}

	return recommendations
}

// saveToFile 保存记录到文件
func (m *ScanMonitor) saveToFile() {
	m.mu.Lock()
	data := m.records
	m.mu.Unlock()

	if len(data) == 0 {
		return
	}

	// 确保目录存在
	if err := os.MkdirAll(filepath.Dir(m.dataPath), 0755); err != nil {
		return
	}

	// 序列化为JSON
	jsonData, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return
	}

	// 写入文件
	tmpPath := m.dataPath + ".tmp"
	if err := os.WriteFile(tmpPath, jsonData, 0644); err != nil {
		return
	}

	// 原子替换
	os.Rename(tmpPath, m.dataPath)
}

// loadFromFile 从文件加载记录
func (m *ScanMonitor) loadFromFile() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	data, err := os.ReadFile(m.dataPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}

	var records []ScanPerformanceRecord
	if err := json.Unmarshal(data, &records); err != nil {
		return err
	}

	m.records = records
	return nil
}
