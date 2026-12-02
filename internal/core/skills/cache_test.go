package skills

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestHashDirCacheInvalidatesOnContentAndRemoval(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "a.txt")
	if err := os.WriteFile(path, []byte("first"), 0600); err != nil {
		t.Fatal(err)
	}
	first, err := hashDir(root)
	if err != nil {
		t.Fatal(err)
	}
	again, err := hashDir(root)
	if err != nil || first != again {
		t.Fatal("未变化目录哈希不一致")
	}
	if err := os.WriteFile(path, []byte("other"), 0600); err != nil {
		t.Fatal(err)
	}
	stamp := time.Now().Add(time.Second)
	_ = os.Chtimes(path, stamp, stamp)
	changed, err := hashDir(root)
	if err != nil || changed == first {
		t.Fatal("同大小改写未失效")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	removed, err := hashDir(root)
	if err != nil || removed == changed {
		t.Fatal("删除文件未失效")
	}
}
