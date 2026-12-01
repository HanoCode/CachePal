package services

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/HanoCode/CachePal/internal/core/diskanalysis"
)

func newDiskService(t *testing.T, enabled bool) *DiskAnalysisService {
	t.Helper()
	ss := &SettingsService{path: filepath.Join(t.TempDir(), "settings.json")}
	st := ss.DefaultSettings()
	st.SysmaintDisk = enabled
	if msg := ss.SaveSettings(st); msg != "" {
		t.Fatalf("SaveSettings: %s", msg)
	}
	return &DiskAnalysisService{Settings: ss}
}

func TestDiskAnalysisDeniedWhenDisabled(t *testing.T) {
	svc := newDiskService(t, false)
	if got := svc.Volumes(); !got.Denied || len(got.Volumes) != 0 {
		t.Errorf("disabled Volumes = %+v, want denied", got)
	}
	if got := svc.Result("whatever"); !got.Denied {
		t.Errorf("disabled Result = %+v, want denied", got)
	}
	if got := svc.Remainder("whatever", 0, 10); !got.Denied {
		t.Errorf("disabled Remainder = %+v, want denied", got)
	}
	if got := svc.Snapshots("/tmp"); !got.Denied {
		t.Errorf("disabled Snapshots = %+v, want denied", got)
	}
	if got := svc.Diff("/tmp", "a", "b"); !got.Denied {
		t.Errorf("disabled Diff = %+v, want denied", got)
	}
	if got := svc.StartScan("/tmp"); got != "" {
		t.Errorf("disabled StartScan = %q, want empty", got)
	}
	if got := svc.Reveal("/tmp"); got == "" {
		t.Error("disabled Reveal 应返回提示")
	}
	if got := svc.StartScan("   "); got != "" {
		t.Errorf("空路径 StartScan = %q, want empty", got)
	}
	res := svc.Delete("scan-1", []string{"/tmp/x"})
	if res.DeletedCount != 0 || len(res.Items) != 1 || res.Items[0].Status != "failed" {
		t.Errorf("disabled Delete = %+v, want single failure", res)
	}
	if svc.Undo("nope") {
		t.Error("disabled Undo 应返回 false")
	}
}

func TestDiskAnalysisEnabledFlow(t *testing.T) {
	svc := newDiskService(t, true)
	// ServiceStartup 装配会话/快照/缓存/删除底座（真实 home 下的 .cachepal）。
	if err := svc.ServiceStartup(context.Background(), application.ServiceOptions{}); err != nil {
		t.Fatal(err)
	}

	// 标准文件夹与最近路径。
	folders := svc.StandardFolders()
	if folders.Denied || len(folders.Folders) == 0 || folders.Home == "" {
		t.Fatalf("StandardFolders = %+v", folders)
	}

	// Result：会话未命中。
	if got := svc.Result("nope"); got.Error == "" || len(got.Entries) != 0 {
		t.Errorf("unknown Result = %+v", got)
	}
	if got := svc.Remainder("nope", 0, 10); got.Error == "" {
		t.Errorf("unknown Remainder = %+v", got)
	}

	// 删除：会话不存在 → 拒绝；会话内不存在的路径 → 跳过。
	if got := svc.Delete("no-such-scan", []string{"/tmp/x"}); got.Items[0].Status != "failed" {
		t.Errorf("Delete without session = %+v, want failed", got)
	}
	svc.disk["scan-1"] = &diskSession{
		sizes: map[string]int64{folders.Home + "/.ssh": 1},
		isDir: map[string]bool{folders.Home + "/.ssh": true},
	}
	got := svc.Delete("scan-1", []string{"/not/in/session"})
	if got.SkippedCount != 1 || got.Items[0].Note != "路径不在扫描结果中" {
		t.Errorf("Delete 会话外路径 = %+v", got)
	}
	// 受保护路径（凭证红线，不依赖规则库加载）→ 跳过，不产生任何移动。
	got = svc.Delete("scan-1", []string{folders.Home + "/.ssh"})
	if got.SkippedCount != 1 || got.Items[0].Note != "受保护的路径已跳过" {
		t.Errorf("Delete 受保护路径 = %+v", got)
	}
	if svc.Undo("no-journal") {
		t.Error("无日志 Undo 应返回 false")
	}
}

func TestDiskResultProjection(t *testing.T) {
	svc := newDiskService(t, true)
	if err := svc.ServiceStartup(context.Background(), application.ServiceOptions{}); err != nil {
		t.Fatal(err)
	}

	// 直接向会话注入一个超限结果，验证可见截断与余量计数。
	res := &diskanalysis.Result{ScanID: "s1", Root: "/tmp/r", Entries: make([]diskanalysis.EntryInfo, diskanalysis.VisibleEntryLimit+5)}
	for i := range res.Entries {
		res.Entries[i] = diskanalysis.EntryInfo{Name: diskEntryName(i), Path: "/tmp/r/f" + diskEntryName(i), Bytes: int64(len(res.Entries) - i)}
	}
	svc.session.Put(res)
	got := svc.Result("s1")
	if len(got.Entries) != diskanalysis.VisibleEntryLimit || got.RemainderCount != 5 {
		t.Fatalf("投影异常: entries=%d remainder=%d", len(got.Entries), got.RemainderCount)
	}
	page := svc.Remainder("s1", 0, 3)
	if len(page.Entries) != 3 || page.Total != 5 {
		t.Fatalf("余量分页异常: %+v", page)
	}
}

// diskEntryName 与测试内 twoDigits 同义（core 包的名字不跨包复用）。
func diskEntryName(i int) string {
	switch {
	case i < 10:
		return "000" + string(rune('0'+i))
	case i < 100:
		return "00" + string(rune('0'+i/10)) + string(rune('0'+i%10))
	default:
		return string(rune('0'+i/100)) + string(rune('0'+(i/10)%10)) + string(rune('0'+i%10))
	}
}
