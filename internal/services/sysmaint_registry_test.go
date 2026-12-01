package services

import (
	"path/filepath"
	"testing"
)

func TestRegistryDeniedWhenDisabled(t *testing.T) {
	ss := &SettingsService{path: filepath.Join(t.TempDir(), "settings.json")}
	st := ss.DefaultSettings()
	st.SysmaintRegistry = false
	if msg := ss.SaveSettings(st); msg != "" {
		t.Fatalf("SaveSettings: %s", msg)
	}
	svc := &RegistryService{Settings: ss}
	if got := svc.Scan(); !got.Denied {
		t.Errorf("disabled Scan = %+v, want denied", got)
	}
	if got := svc.Delete([]string{"foo.exe"}); got.OK || got.Message == "" {
		t.Errorf("disabled Delete = %+v, want denied with message", got)
	}
}

func TestRegistryDeleteRejectsUnknownName(t *testing.T) {
	// 非 Windows 宿主 Scan 返回空清单 → 任何 name 都不在清单 → 拒绝；
	// Windows 宿主同理（随机 name 不会命中）。两条路径都验证 fail-closed。
	ss := &SettingsService{path: filepath.Join(t.TempDir(), "settings.json")}
	st := ss.DefaultSettings()
	st.SysmaintRegistry = true
	if msg := ss.SaveSettings(st); msg != "" {
		t.Fatalf("SaveSettings: %s", msg)
	}
	svc := &RegistryService{Settings: ss}
	got := svc.Delete([]string{"cachepal-test-nonexistent-app"})
	if got.OK {
		t.Errorf("unknown name Delete = %+v, want rejected", got)
	}
	if got.Message == "" {
		t.Error("rejection must carry a message")
	}
}
