package services

import (
	"path/filepath"
	"testing"
)

func TestSlimDeniedWhenDisabled(t *testing.T) {
	ss := &SettingsService{path: filepath.Join(t.TempDir(), "settings.json")}
	st := ss.DefaultSettings()
	st.SysmaintSlim = false
	if msg := ss.SaveSettings(st); msg != "" {
		t.Fatalf("SaveSettings: %s", msg)
	}
	svc := &SlimService{Settings: ss}
	if got := svc.List(); !got.Denied {
		t.Errorf("disabled List = %+v, want denied", got)
	}
}

func TestSlimListShape(t *testing.T) {
	// 非 Windows 宿主 Items() 返回空：只验证不 denied 且无 panic。
	ss := &SettingsService{path: filepath.Join(t.TempDir(), "settings.json")}
	st := ss.DefaultSettings()
	st.SysmaintSlim = true
	if msg := ss.SaveSettings(st); msg != "" {
		t.Fatalf("SaveSettings: %s", msg)
	}
	svc := &SlimService{Settings: ss}
	got := svc.List()
	if got.Denied {
		t.Error("enabled List should not be denied")
	}
	// Windows 专属字段约束在任何平台都成立的条件下不可测，这里仅保证结构。
}
