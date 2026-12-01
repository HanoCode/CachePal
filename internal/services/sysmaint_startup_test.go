package services

import (
	"path/filepath"
	"testing"
)

func TestStartupListDeniedWhenDisabled(t *testing.T) {
	ss := &SettingsService{path: filepath.Join(t.TempDir(), "settings.json")}
	st := ss.DefaultSettings()
	st.SysmaintStartup = false
	if msg := ss.SaveSettings(st); msg != "" {
		t.Fatalf("SaveSettings: %s", msg)
	}
	svc := &StartupService{Settings: ss}
	got := svc.List()
	if !got.Denied || len(got.Items) != 0 {
		t.Errorf("disabled List = %+v, want denied", got)
	}
	if res := svc.Toggle("whatever", false); res.Outcome != "denied" {
		t.Errorf("disabled Toggle = %+v, want denied", res)
	}
}

func TestStartupToggleRejectsUnknownLabel(t *testing.T) {
	// 开启后：清单外 label 拒绝（对齐 skills「清单外路径一律拒绝」语义）。
	ss := &SettingsService{path: filepath.Join(t.TempDir(), "settings.json")}
	st := ss.DefaultSettings()
	st.SysmaintStartup = true
	if msg := ss.SaveSettings(st); msg != "" {
		t.Fatalf("SaveSettings: %s", msg)
	}
	svc := &StartupService{Settings: ss}
	// 该 label 不存在于真实 LaunchAgents（tempdir 随机名，不会撞真名）。
	if res := svc.Toggle("cachepal-test-nonexistent-agent", false); res.Outcome != "denied" {
		t.Errorf("unknown label = %+v, want denied", res)
	}
}

func TestStartupListEnabled(t *testing.T) {
	// 开启后 List 不返回 denied；条目内容取决于宿主环境，只验证结构。
	ss := &SettingsService{path: filepath.Join(t.TempDir(), "settings.json")}
	st := ss.DefaultSettings()
	st.SysmaintStartup = true
	if msg := ss.SaveSettings(st); msg != "" {
		t.Fatalf("SaveSettings: %s", msg)
	}
	svc := &StartupService{Settings: ss}
	got := svc.List()
	if got.Denied {
		t.Error("enabled List should not be denied")
	}
	for _, it := range got.Items {
		if it.Label == "" || it.Path == "" {
			t.Errorf("item missing label/path: %+v", it)
		}
		if it.Source != "user" && it.Source != "system" {
			t.Errorf("bad source %q: %+v", it.Source, it)
		}
		if it.Source == "system" && it.CanToggle {
			t.Errorf("system item must be read-only: %+v", it)
		}
	}
}
