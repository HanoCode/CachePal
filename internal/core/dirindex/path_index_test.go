package dirindex

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestIndexedChangesRespectPathBoundaries(t *testing.T) {
	root := t.TempDir()
	index := Open(nil)
	for _, name := range []string{"a", "a/sub", "ab"} {
		dir := filepath.Join(root, name)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		index.Put(dir, 10, 1, time.Now())
	}
	index.MarkChanged(filepath.Join(root, "a", "file"))
	if _, _, ok := index.Lookup(filepath.Join(root, "a")); ok {
		t.Fatal("祖先未置脏")
	}
	if _, _, ok := index.Lookup(filepath.Join(root, "ab")); !ok {
		t.Fatal("相似前缀目录被误置脏")
	}
	if _, _, ok := index.Lookup(filepath.Join(root, "a/sub")); !ok {
		t.Fatal("无关子树被误置脏")
	}
	index.MarkChanged(filepath.Join(root, "a"))
	if _, _, ok := index.Lookup(filepath.Join(root, "a/sub")); ok {
		t.Fatal("目录事件未置脏后代")
	}
	index.MarkChanged(root)
	if _, _, ok := index.Lookup(filepath.Join(root, "ab")); ok {
		t.Fatal("根目录事件未覆盖后代")
	}
}
