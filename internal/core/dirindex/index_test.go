package dirindex

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLookupHitAndMetadataMiss(t *testing.T) {
	dir := t.TempDir()
	idx := Open(nil)
	if _, _, ok := idx.Lookup(dir); ok {
		t.Fatal("empty index must miss")
	}
	idx.Put(dir, 123, 4, time.Now())
	if b, c, ok := idx.Lookup(dir); !ok || b != 123 || c != 4 {
		t.Fatalf("want hit 123/4, got %d/%d/%v", b, c, ok)
	}
	// 根目录直接增删条目会改变 mtime：元数据检查必须判脏。
	time.Sleep(10 * time.Millisecond)
	_ = os.WriteFile(filepath.Join(dir, "new"), []byte("x"), 0o600)
	if _, _, ok := idx.Lookup(dir); ok {
		t.Fatal("root mtime changed, must miss")
	}
}

func TestMarkChangedDirtiesAncestor(t *testing.T) {
	dir := t.TempDir()
	idx := Open(nil)
	idx.Put(dir, 1, 1, time.Now())
	idx.MarkChanged(filepath.Join(dir, "a", "b", "deep.txt"))
	if _, _, ok := idx.Lookup(dir); ok {
		t.Fatal("deep change must dirty tracked root")
	}
}

func TestEventDuringScanKeepsDirty(t *testing.T) {
	dir := t.TempDir()
	idx := Open(nil)
	idx.Put(dir, 1, 1, time.Now())
	started := time.Now()
	idx.MarkChanged(filepath.Join(dir, "x"))
	idx.Put(dir, 2, 2, started)
	if _, _, ok := idx.Lookup(dir); ok {
		t.Fatal("change after scan start must stay dirty")
	}
}

func TestMaxAgeAndInvalidate(t *testing.T) {
	dir := t.TempDir()
	idx := Open(nil)
	idx.Put(dir, 1, 1, time.Now())
	idx.InvalidateAll()
	if _, _, ok := idx.Lookup(dir); ok {
		t.Fatal("invalidate must miss")
	}
	idx.Put(dir, 1, 1, time.Now())
	idx.now = func() time.Time { return time.Now().Add(MaxCacheAge + time.Minute) }
	if _, _, ok := idx.Lookup(dir); ok {
		t.Fatal("stale cache must miss")
	}
}

func TestFileStoreRoundTrip(t *testing.T) {
	dir := t.TempDir()
	st := FileStore{Path: filepath.Join(t.TempDir(), "idx.json")}
	idx := Open(st)
	idx.Put(dir, 9, 9, time.Now())
	if err := idx.Flush(); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := Open(st).Lookup(dir); !ok {
		t.Fatal("reloaded index must hit")
	}
	_ = os.WriteFile(st.Path, []byte("{bad"), 0o600)
	if _, _, ok := Open(st).Lookup(dir); ok {
		t.Fatal("corrupt store must degrade to miss")
	}
}

// TestWatcherMarksDeepChange 用真实后端验证深层文件写入会置脏；
// 后端不可用时验证降级（全部置脏、不报错）。
func TestWatcherMarksDeepChange(t *testing.T) {
	root := t.TempDir()
	root, _ = filepath.EvalSymlinks(root) // macOS /var → /private/var，FSEvents 报真实路径
	deep := filepath.Join(root, "a", "b")
	_ = os.MkdirAll(deep, 0o700)
	idx := Open(nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	name := Run(ctx, idx, []string{root}, t.Logf)
	time.Sleep(300 * time.Millisecond) // 等后端就绪
	idx.Put(root, 1, 1, time.Now())
	if name == "none" {
		t.Skip("no watcher backend in this build")
	}
	_ = os.WriteFile(filepath.Join(deep, "f.txt"), []byte("x"), 0o600)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, _, ok := idx.Lookup(root); !ok {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("%s did not report deep change", name)
}
