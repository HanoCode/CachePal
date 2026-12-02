// Package state 集中解析 CachePal 在用户机器上的持久化位置与只读快照。
//
// GUI（services）、CLI、MCP server 三方必须读同一份 settings.json /
// scan-history.json / journals，否则「界面里看到的历史」和「agent 看到的历史」
// 会分叉。这里只做路径解析与只读加载，写入仍由各层自己负责。
package state

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"

	"github.com/HanoCode/CachePal/internal/core/clean"
)

// Dir 返回配置目录：优先 UserConfigDir/CachePal，退化到 ~/.cachepal。
// 两者都拿不到时返回空串，调用方应视为「不持久化」。
func Dir() string {
	if cfgDir, err := os.UserConfigDir(); err == nil && cfgDir != "" {
		return filepath.Join(cfgDir, "CachePal")
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".cachepal")
	}
	return ""
}

// SettingsPath 返回 settings.json 路径（可能为空）。
func SettingsPath() string {
	dir := Dir()
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "settings.json")
}

// ScanHistoryPath 返回 scan-history.json 路径（可能为空）。
func ScanHistoryPath() string {
	dir := Dir()
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "scan-history.json")
}

// JournalDir 返回清理台账目录。台账固定在 ~/.cachepal/journals，
// 与配置文件不同目录：它是恢复用的运行事实，不跟随配置迁移。
func JournalDir() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".cachepal", "journals")
}

// Settings 是跨层共享的设置子集：只包含无头调用方真正需要的字段。
// 其余字段由 services 层独占，避免这里变成第二份设置结构。
type Settings struct {
	ScanRoots []string `json:"scanRoots"`
	SkillDirs []string `json:"skillDirs"`
}

// LoadSettings 读取设置；文件缺失或损坏时返回零值（调用方按默认处理）。
func LoadSettings() Settings {
	var st Settings
	path := SettingsPath()
	if path == "" {
		return st
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return st
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		return Settings{}
	}
	return st
}

// ScanRecord 是 scan-history.json 的一条记录，字段与 services.ScanHistoryDTO 一致。
type ScanRecord struct {
	StartedAt        string `json:"startedAt"`
	DurationMs       int64  `json:"durationMs"`
	SourceCount      int    `json:"sourceCount"`
	ItemCount        int    `json:"itemCount"`
	ReclaimableBytes int64  `json:"reclaimableBytes"`
}

// LoadScanHistory 读取历次扫描摘要（最新在前）。无文件或损坏时返回空切片，
// 而不是 nil：JSON 消费方按数组遍历，null 会让它们崩。
func LoadScanHistory() []ScanRecord {
	out := make([]ScanRecord, 0)
	path := ScanHistoryPath()
	if path == "" {
		return out
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return []ScanRecord{}
	}
	return out
}

// PendingJournals 列出仍处于 running 状态的清理台账，即崩溃后待恢复的任务。
func PendingJournals() []*clean.Journal {
	dir := JournalDir()
	if dir == "" {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var pending []*clean.Journal
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".json" {
			continue
		}
		j, err := clean.LoadJournal(filepath.Join(dir, e.Name()))
		if err != nil || j == nil || j.Status != clean.JournalRunning {
			continue
		}
		pending = append(pending, j)
	}
	sort.Slice(pending, func(i, k int) bool {
		return pending[i].StartedAt < pending[k].StartedAt
	})
	return pending
}
