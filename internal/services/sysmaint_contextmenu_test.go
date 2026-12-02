package services

import (
	"path/filepath"
	"runtime"
	"testing"
)

func TestContextMenuDeniedWhenDisabled(t *testing.T) {
	ss := &SettingsService{path: filepath.Join(t.TempDir(), "settings.json")}
	st := ss.DefaultSettings()
	st.SysmaintContextMenu = false
	if msg := ss.SaveSettings(st); msg != "" {
		t.Fatalf("SaveSettings: %s", msg)
	}
	svc := &ContextMenuService{Settings: ss}
	if got := svc.Scan(); !got.Denied {
		t.Errorf("disabled Scan = %+v, want denied", got)
	}
	if got := svc.Delete(nil); got.Message == "" {
		t.Errorf("disabled Delete = %+v, want denied with message", got)
	}
	if got := svc.OpenBackupDir(); got == "" {
		t.Error("disabled OpenBackupDir should return error message")
	}
}

func TestContextMenuDefaultOff(t *testing.T) {
	ss := &SettingsService{}
	if ss.DefaultSettings().SysmaintContextMenu {
		t.Fatal("sysmaintContextMenu must default to false")
	}
}

func TestContextMenuScanNonWindows(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("non-Windows host only")
	}
	ss := &SettingsService{path: filepath.Join(t.TempDir(), "settings.json")}
	st := ss.DefaultSettings()
	st.SysmaintContextMenu = true
	if msg := ss.SaveSettings(st); msg != "" {
		t.Fatalf("SaveSettings: %s", msg)
	}
	svc := &ContextMenuService{Settings: ss}
	got := svc.Scan()
	if got.Denied || len(got.Entries) != 0 {
		t.Fatalf("non-Windows Scan = %+v, want empty non-denied", got)
	}
}
