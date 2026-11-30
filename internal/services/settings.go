package services

import (
	"context"
	"encoding/json"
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
	CustomRulesDir  string `json:"customRulesDir"`
	AutoUpdateRules bool   `json:"autoUpdateRules"`

	// Updates
	AutoCheckUpdates bool `json:"autoCheckUpdates"`

	// Advanced
	ConfirmPolicy    string `json:"confirmPolicy"`
	ScanSystemCaches bool   `json:"scanSystemCaches"`
}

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
		AutoUpdateRules:    true,
		ConfirmPolicy:      "non-regenerable",
		ScanSystemCaches:   false,
		AutoCheckUpdates:   true,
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
	return merged
}

// SaveSettings persists the full settings object, creating the config dir if
// needed. It returns an error string (not error) because Wails bindings
// surface a Go error as a rejected promise; the frontend prefers a message.
func (s *SettingsService) SaveSettings(st Settings) string {
	if s.path == "" {
		return "settings path unavailable"
	}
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
	return ""
}
