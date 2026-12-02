package services

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// newTestSettings returns a SettingsService whose config path points into a
// temp dir, so tests never touch the real user config.
func newTestSettings(t *testing.T) *SettingsService {
	t.Helper()
	s := &SettingsService{path: filepath.Join(t.TempDir(), "CachePal", "settings.json")}
	return s
}

// TestLoadSettingsDefaultsOnMissing confirms a fresh install (no file) returns
// the built-in defaults rather than zero values.
func TestLoadSettingsDefaultsOnMissing(t *testing.T) {
	s := newTestSettings(t)
	got := s.LoadSettings()
	def := s.DefaultSettings()
	if !reflect.DeepEqual(got, def) {
		t.Errorf("LoadSettings with no file = %+v, want defaults %+v", got, def)
	}
	// Spot-check the fields the UI relies on.
	if got.Theme != "light" || got.CloseAction != "tray" || got.DefaultMethod != "trash" {
		t.Errorf("defaults missing expected values: %+v", got)
	}
	// Only AI Agent and dev tools are selected by default.
	if want := []string{"agent", "devtool"}; !reflect.DeepEqual(got.ScanCategories, want) {
		t.Errorf("default scan categories = %v, want %v", got.ScanCategories, want)
	}
}

// TestSaveThenLoadRoundTrip confirms SaveSettings persists and LoadSettings
// reads back the same object.
func TestSaveThenLoadRoundTrip(t *testing.T) {
	s := newTestSettings(t)
	want := s.DefaultSettings()
	want.Theme = "dark"
	want.KeepRecentDays = 14
	want.AutoClean = true

	if msg := s.SaveSettings(want); msg != "" {
		t.Fatalf("SaveSettings returned error: %s", msg)
	}
	got := s.LoadSettings()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("round-trip mismatch:\n got %+v\nwant %+v", got, want)
	}
}

// TestLoadSettingsMergesOverPartialFile confirms a partially-written or older
// settings file never blanks a field: missing keys fall back to defaults, and
// only keys present in the file are overridden.
func TestLoadSettingsMergesOverPartialFile(t *testing.T) {
	s := newTestSettings(t)
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		t.Fatal(err)
	}
	// Write a file with only one key set.
	partial := map[string]any{"theme": "dark"}
	raw, _ := json.Marshal(partial)
	if err := os.WriteFile(s.path, raw, 0o644); err != nil {
		t.Fatal(err)
	}

	got := s.LoadSettings()
	def := s.DefaultSettings()
	if got.Theme != "dark" {
		t.Errorf("theme = %q, want the persisted %q", got.Theme, "dark")
	}
	// Everything else must still be the default, not zero.
	if got.Language != def.Language || got.DefaultMethod != def.DefaultMethod || got.KeepRecentDays != def.KeepRecentDays {
		t.Errorf("partial file blanked defaults: %+v", got)
	}
}

// TestLoadSettingsMigratesLegacyCategories confirms old settings that persisted
// the previous "all categories" default are narrowed to the new default once.
func TestLoadSettingsMigratesLegacyCategories(t *testing.T) {
	s := newTestSettings(t)
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{"scanCategories": legacyScanCategories})
	if err := os.WriteFile(s.path, raw, 0o644); err != nil {
		t.Fatal(err)
	}

	got := s.LoadSettings()
	if !reflect.DeepEqual(got.ScanCategories, defaultScanCategories) {
		t.Errorf("legacy categories = %v, want default %v", got.ScanCategories, defaultScanCategories)
	}
	if got.SettingsVersion != 3 {
		t.Errorf("SettingsVersion = %d, want 3", got.SettingsVersion)
	}
}

// TestPerfGateDefaultsOff confirms the performance gate is opt-in: a fresh
// install must not block scans or cleans on resource pressure.
func TestPerfGateDefaultsOff(t *testing.T) {
	s := newTestSettings(t)
	if def := s.DefaultSettings(); def.PerfGate {
		t.Errorf("DefaultSettings().PerfGate = true, want false")
	}
	if got := s.LoadSettings(); got.PerfGate {
		t.Errorf("LoadSettings() with no file: PerfGate = true, want false")
	}
}

// TestLoadSettingsMigratesPerfGate confirms a v2 file that carried the old
// "gate on" default is migrated to off, while an explicit v3 opt-in survives.
func TestLoadSettingsMigratesPerfGate(t *testing.T) {
	s := newTestSettings(t)
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{"settingsVersion": 2, "perfGate": true})
	if err := os.WriteFile(s.path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := s.LoadSettings(); got.PerfGate {
		t.Errorf("v2 perfGate = true, want migrated to false")
	}

	// 用户在新版本里主动开启后，必须原样保留。
	opted := s.DefaultSettings()
	opted.PerfGate = true
	if msg := s.SaveSettings(opted); msg != "" {
		t.Fatalf("SaveSettings: %s", msg)
	}
	if got := s.LoadSettings(); !got.PerfGate {
		t.Errorf("explicit v3 opt-in lost: perfGate = false, want true")
	}
}

// TestLoadSettingsKeepsExplicitAllCategories confirms a v2 save that explicitly
// selected every category is not narrowed again on later loads.
func TestLoadSettingsKeepsExplicitAllCategories(t *testing.T) {
	s := newTestSettings(t)
	want := s.DefaultSettings()
	want.ScanCategories = append([]string{}, legacyScanCategories...)
	if msg := s.SaveSettings(want); msg != "" {
		t.Fatalf("SaveSettings: %s", msg)
	}
	got := s.LoadSettings()
	if !reflect.DeepEqual(got.ScanCategories, legacyScanCategories) {
		t.Errorf("explicit all categories = %v, want %v", got.ScanCategories, legacyScanCategories)
	}
}

// TestLoadSettingsFallsBackOnCorruptFile confirms a corrupt JSON file is treated
// as absent (defaults) rather than erroring the UI.
func TestLoadSettingsFallsBackOnCorruptFile(t *testing.T) {
	s := newTestSettings(t)
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.path, []byte("{not valid json"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := s.LoadSettings()
	if !reflect.DeepEqual(got, s.DefaultSettings()) {
		t.Errorf("corrupt file did not fall back to defaults: %+v", got)
	}
}

// TestSaveSettingsCreatesConfigDir confirms SaveSettings creates the config dir
// when it doesn't exist yet (first run).
func TestSaveSettingsCreatesConfigDir(t *testing.T) {
	s := newTestSettings(t)
	if msg := s.SaveSettings(s.DefaultSettings()); msg != "" {
		t.Fatalf("SaveSettings: %s", msg)
	}
	if _, err := os.Stat(s.path); err != nil {
		t.Errorf("settings file not created: %v", err)
	}
}

// TestSysmaintSettingBoolWhiteBox 验证 SettingBool 在真实持久化路径下的读写一致，
// 以及未知键 fail-closed。SettingBool 供托盘与 sysmaint 服务做开关判断。
func TestSysmaintSettingBoolWhiteBox(t *testing.T) {
	ss := &SettingsService{path: filepath.Join(t.TempDir(), "settings.json")}
	st := ss.DefaultSettings()
	st.SysmaintProcess = true
	st.SysmaintMetrics = false
	if msg := ss.SaveSettings(st); msg != "" {
		t.Fatalf("SaveSettings: %s", msg)
	}
	if !SettingBool(ss, "sysmaintProcess") {
		t.Error("sysmaintProcess should be true after save")
	}
	if SettingBool(ss, "sysmaintMetrics") {
		t.Error("sysmaintMetrics should be false after save")
	}
	if SettingBool(ss, "unknownKey") || SettingBool(nil, "sysmaintProcess") {
		t.Error("unknown key / nil service must return false")
	}
}
