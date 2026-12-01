package services

import (
	"path/filepath"
	"testing"
)

func TestUninstallDeniedWhenDisabled(t *testing.T) {
	ss := &SettingsService{path: filepath.Join(t.TempDir(), "settings.json")}
	st := ss.DefaultSettings()
	st.SysmaintUninstall = false
	if msg := ss.SaveSettings(st); msg != "" {
		t.Fatalf("SaveSettings: %s", msg)
	}
	svc := &UninstallService{Settings: ss}
	if got := svc.List(); !got.Denied {
		t.Errorf("disabled List = %+v, want denied", got)
	}
	if got := svc.Size("/tmp"); got != 0 {
		t.Errorf("disabled Size = %d, want 0", got)
	}
	res := svc.Uninstall("/Applications/Foo.app", nil)
	if res.DeletedCount != 0 || len(res.Items) != 1 || res.Items[0].Status != "failed" {
		t.Errorf("disabled Uninstall = %+v, want single failure", res)
	}
}

func TestUninstallRejectsUnknownPath(t *testing.T) {
	ss := &SettingsService{path: filepath.Join(t.TempDir(), "settings.json")}
	st := ss.DefaultSettings()
	st.SysmaintUninstall = true
	if msg := ss.SaveSettings(st); msg != "" {
		t.Fatalf("SaveSettings: %s", msg)
	}
	svc := &UninstallService{Settings: ss}
	// 清单外路径（不存在 .app）拒绝；这里不走 executor（提前 return，无需 ctx）。
	res := svc.Uninstall("/Applications/NoSuchApp-XYZ.app", nil)
	if res.DeletedCount != 0 || res.Items[0].Note == "" {
		t.Errorf("unknown path = %+v, want rejected with note", res)
	}
}
