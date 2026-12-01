package services

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// lastScanFile 保存最近一次成功扫描的结果，路径与 settings.json 同目录，
// 便于用户直接查看或备份。
const lastScanFile = "last-scan.json"

// lastScanPath 解析持久化文件路径；没有可用配置目录时返回空串（不持久化）。
func lastScanPath() string {
	if cfgDir, err := os.UserConfigDir(); err == nil && cfgDir != "" {
		return filepath.Join(cfgDir, "CachePal", lastScanFile)
	}
	if home := homeDir(); home != "" {
		return filepath.Join(home, ".cachepal", lastScanFile)
	}
	return ""
}

// saveLastScan 在每次成功扫描后覆写文件。写入失败不阻断扫描结果返回。
func saveLastScan(s SummaryDTO) error {
	path := lastScanPath()
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0o644)
}

// LastScan 返回上次成功扫描保存的结果。ScannedAt 为空表示尚无保存结果
// （文件不存在或损坏时同样返回空值，由前端保持空态）。
func (t *TaskService) LastScan() SummaryDTO {
	path := lastScanPath()
	if path == "" {
		return SummaryDTO{}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return SummaryDTO{}
	}
	var s SummaryDTO
	if err := json.Unmarshal(raw, &s); err != nil {
		return SummaryDTO{}
	}
	t.mu.Lock()
	t.lastSummary = s
	t.mu.Unlock()
	return s
}
