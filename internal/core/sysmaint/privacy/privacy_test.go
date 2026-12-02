package privacy

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/HanoCode/CachePal/internal/core/clean"
	"github.com/HanoCode/CachePal/internal/core/safety"
	"github.com/HanoCode/CachePal/internal/core/trash"
)

// fakeTrash 模拟回收站：移走原路径并记录可恢复副本，可切换不可用。
type fakeTrash struct {
	available bool
	copies    map[string]string
}

func (f *fakeTrash) Move(_ context.Context, paths []string) ([]trash.Entry, error) {
	if !f.available {
		return nil, errors.New("trash unavailable")
	}
	var moved []trash.Entry
	for _, p := range paths {
		fi, _ := os.Stat(p)
		var sz int64
		if fi != nil {
			sz = fi.Size()
		}
		copyPath := filepath.Join(os.TempDir(), "privacy-test-"+filepath.Base(p))
		if err := os.Rename(p, copyPath); err != nil {
			return moved, err
		}
		f.copies[p] = copyPath
		moved = append(moved, trash.Entry{OriginalPath: p, TrashedName: copyPath, Size: sz})
	}
	return moved, nil
}
func (f *fakeTrash) Name() string    { return "test-trash" }
func (f *fakeTrash) Available() bool { return f.available }

type testEngine struct {
	*Engine
	bin *fakeTrash
	now time.Time
	seq int
}

func newTestEngine(t *testing.T, available bool) *testEngine {
	t.Helper()
	bin := &fakeTrash{available: available, copies: map[string]string{}}
	te := &testEngine{bin: bin, now: time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)}
	te.Engine = NewEngine(clean.NewLocal(safety.NewDefaultPolicy(t.TempDir()), bin), safety.NewDefaultPolicy(t.TempDir()))
	te.Engine.Bin = bin
	te.Engine.Now = func() time.Time { return te.now }
	te.Engine.NewID = func(prefix string) string {
		te.seq++
		return prefix + "-" + string(rune('a'+te.seq))
	}
	return te
}

func (te *testEngine) advance(d time.Duration) { te.now = te.now.Add(d) }

// writeHome 在临时 home 下造出平台 catalog 中 Chrome 缓存/历史/Cookie 的可扫描文件。
func writeHome(t *testing.T, home string) map[string]string {
	t.Helper()
	paths := map[string]string{}
	for _, def := range platformCatalog(home) {
		if def.Path == "" || def.Category == CategoryClipboard {
			continue
		}
		// 只为白名单项建文件；isExcluded 命中的项也要建，以验证被排除。
		if err := os.MkdirAll(filepath.Dir(def.Path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(def.Path, []byte("privacy-test-"+def.ID), 0o600); err != nil {
			t.Fatal(err)
		}
		paths[def.ID] = def.Path
	}
	return paths
}

func TestPrivacyScanBoundaryAndExclusions(t *testing.T) {
	te := newTestEngine(t, true)
	home := t.TempDir()
	writeHome(t, home)

	res, err := te.Scan(context.Background(), home)
	if err != nil {
		t.Fatal(err)
	}
	if res.Platform == "" || res.Boundary != BoundaryNotice {
		t.Fatalf("元信息缺失: %+v", res)
	}
	if len(res.Items) != len(platformCatalog(home)) {
		t.Fatalf("扫描项数不符: got %d, want %d", len(res.Items), len(platformCatalog(home)))
	}
	var clipboard, cookies, cache *Item
	for i := range res.Items {
		switch res.Items[i].Category {
		case CategoryClipboard:
			clipboard = &res.Items[i]
		case CategoryCookies:
			cookies = &res.Items[i]
		case CategoryCache:
			if cache == nil {
				cache = &res.Items[i]
			}
		}
	}
	if clipboard == nil || clipboard.Excluded == "" || clipboard.SizeBytes != 0 {
		t.Fatalf("剪贴板必须只读排除: %+v", clipboard)
	}
	if cookies == nil || !cookies.RequiresSecondConfirm {
		t.Fatalf("Cookies 必须标记二次确认: %+v", cookies)
	}
	if cache == nil || cache.Excluded != "" || cache.SizeBytes <= 0 {
		t.Fatalf("缓存应可扫描: %+v", cache)
	}
}

func TestPrivacyConfirmSecondGateAndExpiry(t *testing.T) {
	te := newTestEngine(t, true)
	home := t.TempDir()
	writeHome(t, home)
	scan, err := te.Scan(context.Background(), home)
	if err != nil {
		t.Fatal(err)
	}
	p, err := te.Prepare(scan.ScanID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Items) == 0 {
		t.Fatal("清单不应为空")
	}
	var cookiesID string
	for _, it := range p.Items {
		if it.RequiresSecondConfirm {
			cookiesID = it.ID
		}
	}
	if cookiesID == "" {
		// 平台 catalog 可能无 cookies（如 Linux 排除 Local Storage），从扫描项推。
		for _, it := range scan.Items {
			if it.Category == CategoryCookies && it.Excluded == "" {
				cookiesID = it.ID
			}
		}
	}

	_, err = te.Confirm(p.ID, []string{"nonexistent"}, false)
	if err == nil {
		t.Fatal("清单外项目应被拒绝")
	}

	// 选一个无需二次确认的项：无二次确认时应该通过。
	var plainID string
	for _, it := range p.Items {
		if !it.RequiresSecondConfirm {
			plainID = it.ID
			break
		}
	}
	if _, err := te.Confirm(p.ID, []string{plainID}, false); err != nil {
		t.Fatalf("普通项无需二次确认: %v", err)
	}
	if cookiesID != "" {
		if _, err := te.Confirm(p.ID, []string{cookiesID}, false); !errors.Is(err, ErrSecondConfirm) {
			t.Fatalf("Cookies 未二次确认应拒绝: %v", err)
		}
		if _, err := te.Confirm(p.ID, []string{cookiesID}, true); err != nil {
			t.Fatalf("Cookies 已二次确认应通过: %v", err)
		}
	}

	// 过期确认不能执行。
	c, _ := te.Confirm(p.ID, []string{plainID}, false)
	te.advance(3 * time.Minute)
	if _, err := te.Execute(context.Background(), c); !errors.Is(err, ErrNotConfirmed) {
		t.Fatalf("过期确认应拒绝: %v", err)
	}
}

func TestPrivacyExecuteTrashRoundTripAndUndo(t *testing.T) {
	te := newTestEngine(t, true)
	home := t.TempDir()
	paths := writeHome(t, home)
	scan, err := te.Scan(context.Background(), home)
	if err != nil {
		t.Fatal(err)
	}
	p, err := te.Prepare(scan.ScanID, nil)
	if err != nil {
		t.Fatal(err)
	}
	// 只勾选缓存，避开 Cookies 的二次确认。
	ids := []string{}
	for _, it := range p.Items {
		if !it.RequiresSecondConfirm {
			ids = append(ids, it.ID)
		}
	}
	c, err := te.Confirm(p.ID, ids, false)
	if err != nil {
		t.Fatal(err)
	}
	res, err := te.Execute(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Restorable || len(res.Items) == 0 {
		t.Fatalf("结果应可恢复: %+v", res)
	}
	moved := 0
	for _, it := range res.Items {
		if it.Status == "moved" {
			moved++
			if _, err := os.Lstat(it.Path); !os.IsNotExist(err) {
				t.Fatalf("清理后原路径应不存在: %s", it.Path)
			}
		}
	}
	if moved == 0 {
		t.Fatalf("没有项被移入回收站: %+v", res.Items)
	}
	// 再次执行同一确认应被拒绝（清单未变但确认已用一次后仍有效；这里验证 digest 绑定：
	// 篡改确认的 digest 必须拒绝）。
	bad := c
	bad.Digest = "tampered"
	if _, err := te.Execute(context.Background(), bad); !errors.Is(err, ErrNotConfirmed) {
		t.Fatalf("digest 不符应拒绝: %v", err)
	}

	undo, err := te.Undo(res.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if len(undo.Restored) == 0 || len(undo.Failed) > 0 {
		t.Fatalf("Undo 应全部成功: %+v", undo)
	}
	for _, id := range ids {
		if orig := paths[id]; orig != "" {
			if _, err := os.Lstat(orig); err != nil {
				t.Fatalf("Undo 后原路径应恢复: %s: %v", orig, err)
			}
		}
	}
}

func TestPrivacyExecuteRefusesWhenTrashUnavailable(t *testing.T) {
	te := newTestEngine(t, false)
	home := t.TempDir()
	writeHome(t, home)
	scan, err := te.Scan(context.Background(), home)
	if err != nil {
		t.Fatal(err)
	}
	p, err := te.Prepare(scan.ScanID, nil)
	if err != nil {
		t.Fatal(err)
	}
	var plainID string
	for _, it := range p.Items {
		if !it.RequiresSecondConfirm {
			plainID = it.ID
			break
		}
	}
	c, _ := te.Confirm(p.ID, []string{plainID}, false)
	if _, err := te.Execute(context.Background(), c); !errors.Is(err, ErrTrashUnavailable) {
		t.Fatalf("回收站不可用应整体拒绝: %v", err)
	}
}

func TestPrivacyPermissionClassification(t *testing.T) {
	if !IsPermissionError(fs.ErrPermission) {
		t.Fatal("os.ErrPermission must be classified as permission error")
	}
	if !IsPermissionError(errors.New("open TCC.db: operation not permitted")) {
		t.Fatal("macOS EPERM text must be classified as permission error")
	}
	if IsPermissionError(errors.New("open cache: no such file or directory")) {
		t.Fatal("missing path must not be classified as permission error")
	}

	issue := NewPermissionIssue([]string{"/tmp/blocked"}, "operation not permitted")
	if issue.Kind == "" || issue.Title == "" || issue.Description == "" || issue.Instructions == "" {
		t.Fatalf("permission guidance must be complete: %+v", issue)
	}
	if len(issue.AffectedPaths) != 1 || issue.AffectedPaths[0] != "/tmp/blocked" {
		t.Fatalf("affected paths must be preserved: %+v", issue)
	}
	if issue.Detail != "operation not permitted" {
		t.Fatalf("detail must be preserved: %+v", issue)
	}
}

func TestPrivacyExclusionListAndBoundary(t *testing.T) {
	list := ExclusionList()
	joined := strings.Join(list, " ")
	for _, want := range []string{"密码", "钥匙串", "token", "AI 会话"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("排除说明缺少 %s: %s", want, joined)
		}
	}
	if Platform() == "" {
		t.Fatal("平台标识不应为空")
	}
}
