package state

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// TestWritePrivatePermissions 验证本机持久化文件只对属主可读，且目录 0700。
// 这些文件记录了用户目录结构，多账户机器上同机其他用户不应能读。
func TestWritePrivatePermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 不区分 POSIX 文件权限位")
	}
	dir := filepath.Join(t.TempDir(), "CachePal")
	path := filepath.Join(dir, "last-scan.json")

	if err := WritePrivate(path, []byte(`{"a":1}`)); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := fi.Mode().Perm(); perm != PrivateFilePerm {
		t.Fatalf("file perm = %o, want %o", perm, PrivateFilePerm)
	}
	di, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if perm := di.Mode().Perm(); perm != PrivateDirPerm {
		t.Fatalf("dir perm = %o, want %o", perm, PrivateDirPerm)
	}

	// 覆盖一个权限过宽的旧文件后，结果仍应是 0600。
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WritePrivate(path, []byte(`{"a":2}`)); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != PrivateFilePerm {
		t.Fatalf("overwrite kept wide permissions: %o", fi.Mode().Perm())
	}
	// 内容写入正确，且没有残留临时文件。
	raw, err := os.ReadFile(path)
	if err != nil || string(raw) != `{"a":2}` {
		t.Fatalf("content = %q, err = %v", raw, err)
	}
	ents, _ := os.ReadDir(dir)
	if len(ents) != 1 {
		t.Fatalf("temporary files leaked: %d entries", len(ents))
	}
}
