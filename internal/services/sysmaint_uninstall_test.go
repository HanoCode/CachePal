package services

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/HanoCode/CachePal/internal/core/clean"
	"github.com/HanoCode/CachePal/internal/core/sysmaint/uninstall"
	"github.com/HanoCode/CachePal/internal/core/trash"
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

func TestUninstallListReportsUnsupportedPlatform(t *testing.T) {
	ss := &SettingsService{path: filepath.Join(t.TempDir(), "settings.json")}
	st := ss.DefaultSettings()
	st.SysmaintUninstall = true
	if msg := ss.SaveSettings(st); msg != "" {
		t.Fatalf("SaveSettings: %s", msg)
	}
	svc := &UninstallService{Settings: ss}
	got := svc.List()
	if uninstall.PlatformSupported() {
		if got.Platform == "" || got.Supported == false {
			t.Fatalf("supported List = %+v, want supported platform", got)
		}
		return
	}
	if got.Supported || got.Error == "" || got.Platform == "" || len(got.Apps) != 0 {
		t.Fatalf("unsupported List = %+v, want explicit error and empty apps", got)
	}
}

func TestCachedListEnrichesDescriptionForOldCache(t *testing.T) {
	// 模拟 12-01 旧缓存：JSON 里没有 description 字段，读取时应按内置库补齐。
	oldDir, oldPath := uninstallUndoDir, uninstallAppsCachePath
	dir := t.TempDir()
	uninstallUndoDir = dir
	uninstallAppsCachePath = filepath.Join(dir, "apps-cache.json")
	defer func() { uninstallUndoDir, uninstallAppsCachePath = oldDir, oldPath }()

	raw := `{"savedAt":"2026-12-01T20:16:01+08:00","apps":[{"name":"AlDente","bundleId":"com.apphousekitchen.aldente-pro","path":"/Applications/AlDente.app"},{"name":"Google Chrome","bundleId":"com.google.Chrome","path":"/Applications/Google Chrome.app"}]}`
	if err := os.WriteFile(uninstallAppsCachePath, []byte(raw), 0o600); err != nil {
		t.Fatalf("write cache: %v", err)
	}

	ss := &SettingsService{path: filepath.Join(dir, "settings.json")}
	st := ss.DefaultSettings()
	st.SysmaintUninstall = true
	if msg := ss.SaveSettings(st); msg != "" {
		t.Fatalf("SaveSettings: %s", msg)
	}
	got := (&UninstallService{Settings: ss}).CachedList()
	if len(got.Apps) != 2 {
		t.Fatalf("CachedList apps = %d, want 2", len(got.Apps))
	}
	for _, app := range got.Apps {
		if app.Description == "" {
			t.Errorf("CachedList 未补齐 %s 的简介", app.Name)
		}
	}
}

func TestUninstallUndoRecordRoundTrip(t *testing.T) {
	oldDir := uninstallUndoDir
	uninstallUndoDir = t.TempDir()
	defer func() { uninstallUndoDir = oldDir }()
	taskID := "test-uninstall-journal"
	defer discardUninstallUndo(taskID)
	results := []clean.Result{{RuleID: "uninstall:test", Moved: []trash.Entry{{OriginalPath: "/tmp/example.app", TrashedName: "/tmp/trash/example.app"}}}}
	if err := saveUninstallUndo(taskID, results); err != nil {
		t.Fatalf("save uninstall undo: %v", err)
	}
	got, err := loadUninstallUndo(taskID)
	if err != nil {
		t.Fatalf("load uninstall undo: %v", err)
	}
	if len(got) != 1 || len(got[0].Moved) != 1 || got[0].Moved[0].OriginalPath != "/tmp/example.app" {
		t.Fatalf("loaded record = %+v", got)
	}
	if _, err := os.Stat(uninstallUndoPath(taskID)); err != nil {
		t.Fatalf("journal missing: %v", err)
	}
}
