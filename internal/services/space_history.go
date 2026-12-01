package services

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
)

// cleanHistoryFile 持久化深度清理（扫描清理）的历史记录，路径与 scan-history.json
// 同目录。其余模块（大文件/重复文件/磁盘分析/应用卸载）各自持久化，见各自文件；
// GetHistory 启动时聚合全部来源，构成统一的「空间变化历史」。
const cleanHistoryFile = "clean-history.json"

func cleanHistoryPath() string {
	if cfgDir, err := os.UserConfigDir(); err == nil && cfgDir != "" {
		return filepath.Join(cfgDir, "CachePal", cleanHistoryFile)
	}
	if home := homeDir(); home != "" {
		return filepath.Join(home, ".cachepal", cleanHistoryFile)
	}
	return ""
}

// loadCleanHistory 读取已保存的深度清理历史（最新在前）。文件不存在或损坏时返回空。
func loadCleanHistory() []HistoryDTO {
	path := cleanHistoryPath()
	if path == "" {
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var list []HistoryDTO
	if err := json.Unmarshal(raw, &list); err != nil {
		log.Println("load clean history:", err)
		return nil
	}
	return list
}

// saveCleanHistory 原子覆写持久化文件；失败只记日志，不影响清理流程。
func saveCleanHistory(list []HistoryDTO) {
	path := cleanHistoryPath()
	if path == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		log.Println("save clean history:", err)
		return
	}
	raw, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		log.Println("save clean history:", err)
		return
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		log.Println("save clean history:", err)
		return
	}
	if err := os.Rename(tmp, path); err != nil {
		log.Println("save clean history:", err)
	}
}

// ClearSpaceHistory 清空全部空间变化历史：深度清理（内存 + 持久化文件）
// 与各系统维护模块（应用卸载/大文件/重复文件/磁盘分析）的历史。只清记录，
// 不触碰回收站或任何用户文件。
func (t *TaskService) ClearSpaceHistory() {
	t.mu.Lock()
	t.history = nil
	t.mu.Unlock()
	saveCleanHistory(nil)
	if t.Uninstall != nil {
		t.Uninstall.ClearHistory()
	}
	if t.LargeFiles != nil {
		t.LargeFiles.ClearHistory()
	}
	if t.Duplicates != nil {
		t.Duplicates.ClearHistory()
	}
	if t.DiskAnalysis != nil {
		t.DiskAnalysis.ClearHistory()
	}
}
