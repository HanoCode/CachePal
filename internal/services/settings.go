package services

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"path/filepath"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// SettingsService persists user preferences to a JSON file under the user's
// config directory. It is a thin Wails binding: the frontend calls
// LoadSettings/SaveSettings and the backend owns the single source of truth,
// replacing the localStorage-based mock in api.ts.
//
// Field names mirror frontend/src/services/types.ts `Settings` exactly, so the
// generated bindings round-trip without a translation layer.
type SettingsService struct {
	path string
}

// Settings mirrors frontend `Settings`. Zero values are not meaningful — the
// frontend always merges over DefaultSettings, and SaveSettings persists the
// full object, so the backend just stores and returns it verbatim.
type Settings struct {
	// General
	Language    string `json:"language"`
	Theme       string `json:"theme"`
	CloseAction string `json:"closeAction"`

	// Cleaning
	DefaultMethod     string `json:"defaultMethod"`
	AutoClean         bool   `json:"autoClean"`
	AutoCleanSchedule string `json:"autoCleanSchedule"`
	KeepRecentDays    int    `json:"keepRecentDays"`

	// Notifications
	NotifyOnComplete   bool `json:"notifyOnComplete"`
	LowDiskThresholdGb int  `json:"lowDiskThresholdGb"`

	// Rules
	CustomRulesDir   string `json:"customRulesDir"`
	MouseHaloEnabled bool   `json:"mouseHaloEnabled"`

	// Updates
	AutoCheckUpdates bool `json:"autoCheckUpdates"`

	// Advanced
	ConfirmPolicy    string `json:"confirmPolicy"`
	ScanSystemCaches bool   `json:"scanSystemCaches"`

	// 启动行为与扫描范围
	AutoScanOnLaunch bool     `json:"autoScanOnLaunch"`
	ScanCategories   []string `json:"scanCategories"`
	AutoStart        bool     `json:"autoStart"`
	// ScanRoots 扫描范围：盘符或目录列表；为空表示全盘。
	ScanRoots []string `json:"scanRoots"`
	// SettingsVersion 用于一次性迁移旧版设置，不暴露给前端。
	SettingsVersion int `json:"settingsVersion"`
}

// defaultScanCategories 是默认勾选的扫描分类：覆盖核心可再生缓存与自定义
// 规则所在的 other；不含需要管理员权限的 system 分类。
var defaultScanCategories = []string{"agent", "devtool", "devenv", "browser", "other"}

// legacyScanCategories 是旧版全选默认值；加载旧配置时迁移为上面的默认集合。
var legacyScanCategories = []string{"agent", "devtool", "devenv", "browser", "system", "other"}

// ServiceStartup resolves the config path once. The signature matches Wails3's
// recognised lifecycle hook so it is invoked automatically at startup.
func (s *SettingsService) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	cfgDir, err := os.UserConfigDir()
	if err != nil {
		// Fall back to the home dotfile so settings still persist.
		home := homeDir()
		if home == "" {
			return nil // nowhere to persist; Load returns defaults
		}
		s.path = filepath.Join(home, ".cachepal", "settings.json")
		return nil
	}
	s.path = filepath.Join(cfgDir, "CachePal", "settings.json")
	return nil
}

// DefaultSettings returns the built-in defaults. They mirror
// api.ts `defaultSettings` so a fresh install matches the mock behaviour.
func (s *SettingsService) DefaultSettings() Settings {
	return Settings{
		Language:           "zh-CN",
		Theme:              "light",
		CloseAction:        "tray",
		DefaultMethod:      "trash",
		AutoClean:          false,
		AutoCleanSchedule:  "weekly",
		KeepRecentDays:     30,
		NotifyOnComplete:   true,
		LowDiskThresholdGb: 20,
		CustomRulesDir:     "~/.cachepal/rules",
		MouseHaloEnabled:   true,
		ConfirmPolicy:      "non-regenerable",
		ScanSystemCaches:   false,
		AutoScanOnLaunch:   false,
		ScanCategories:     append([]string{}, defaultScanCategories...),
		ScanRoots:          []string{},
		AutoCheckUpdates:   true,
		SettingsVersion:    2,
	}
}

// LoadSettings returns the persisted settings, merged over the defaults so a
// partially-written or older file never leaves a field empty. A missing or
// corrupt file falls back to defaults rather than erroring the UI.
func (s *SettingsService) LoadSettings() Settings {
	def := s.DefaultSettings()
	if s.path == "" {
		return def
	}
	raw, err := os.ReadFile(s.path)
	if err != nil {
		return def
	}
	// Decode over the defaults: json.Unmarshal only overwrites keys present in
	// the file, so a partially-written or older file never blanks a field.
	merged := def
	if err := json.Unmarshal(raw, &merged); err != nil {
		return def
	}
	// v1 配置保存了旧版「全分类」默认值；迁移一次到新的默认勾选集合。
	// 用户显式保存过 v2 则原样保留，避免覆盖用户选择。版本号从原始 JSON
	// 读取：merged 已带默认值 2，直接用它无法识别缺少该字段的旧文件。
	var rawVersion struct {
		SettingsVersion int      `json:"settingsVersion"`
		ScanCategories  []string `json:"scanCategories"`
	}
	if err := json.Unmarshal(raw, &rawVersion); err == nil &&
		rawVersion.SettingsVersion < 2 && equalStrings(rawVersion.ScanCategories, legacyScanCategories) {
		merged.ScanCategories = append([]string{}, defaultScanCategories...)
	}
	merged.SettingsVersion = 2
	return merged
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// SaveSettings persists the full settings object, creating the config dir if
// needed. It returns an error string (not error) because Wails bindings
// surface a Go error as a rejected promise; the frontend prefers a message.
func (s *SettingsService) SaveSettings(st Settings) string {
	if s.path == "" {
		return "settings path unavailable"
	}
	// 任何显式保存都视为 v2，避免用户主动全选后被再次迁移。
	st.SettingsVersion = 2
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err.Error()
	}
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err.Error()
	}
	if err := os.WriteFile(s.path, raw, 0o644); err != nil {
		return err.Error()
	}
	if err := SyncAutostart(st.AutoStart); err != nil {
		log.Println("autostart:", err)
	}
	return ""
}
