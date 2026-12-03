package services

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/HanoCode/CachePal/internal/core/rule"
	"github.com/HanoCode/CachePal/internal/core/state"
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
	raw, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	// 扫描结果含用户目录结构与绝对路径：0600 + 0700 目录（见 state.WritePrivate）。
	return state.WritePrivate(path, raw)
}

// readLastScan 从磁盘读取最近一次扫描结果并按当前风险重算 selectable。
// 包级函数，供 TaskService.LastScan 与只读摘要等模块共用。
func readLastScan() SummaryDTO {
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
	// 旧版本缓存里 measure_only 的 selectable=false；按当前风险重算，
	// 避免重启后仍显示「仅测量/不可选」，无需用户重新扫描。
	for i := range s.Sources {
		for j := range s.Sources[i].Items {
			it := &s.Sources[i].Items[j]
			it.Selectable = rule.Risk(it.Risk).Selectable()
		}
	}
	return s
}

// LastScan 返回上次成功扫描保存的结果。ScannedAt 为空表示尚无保存结果
// （文件不存在或损坏时同样返回空值，由前端保持空态）。
func (t *TaskService) LastScan() SummaryDTO {
	s := readLastScan()
	t.mu.Lock()
	t.lastSummary = s
	t.mu.Unlock()
	return s
}
