package scan

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// discoverFixture 在临时目录下构造一棵目录树，返回根目录与写文件/建目录的辅助函数。
func discoverFixture(t *testing.T) (string, func(rel string), func(rel string)) {
	t.Helper()
	root := t.TempDir()
	mk := func(rel string) {
		if err := os.MkdirAll(filepath.Join(root, rel), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(rel string) {
		if err := os.WriteFile(filepath.Join(root, rel), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root, mk, write
}

// TestDiscoverProjectDirsFindsOnlyProjectsWithTarget 验证只返回含 Cargo.toml 且存在 target/ 的项目，
// 没有 target/ 的项目与位于 node_modules 等依赖目录中的项目都不返回。
func TestDiscoverProjectDirsFindsOnlyProjectsWithTarget(t *testing.T) {
	root, mk, write := discoverFixture(t)

	// 有 Cargo.toml 且有 target：应被发现。
	mk("a/target/debug")
	write("a/Cargo.toml")
	// 有 Cargo.toml 但没有 target：不发现。
	mk("b")
	write("b/Cargo.toml")
	// 位于依赖目录中的项目：应跳过。
	mk("c/node_modules/x/target")
	write("c/node_modules/x/Cargo.toml")

	got := discoverProjectDirs(context.Background(), []string{root}, "Cargo.toml", "target", 6)
	want := filepath.Join(root, "a", "target")
	if len(got) != 1 || got[0] != want {
		t.Fatalf("发现结果不正确: got=%v want=[%s]", got, want)
	}
}

// TestDiscoverProjectDirsRespectsMaxDepth 验证超过深度上限的项目不会被发现。
func TestDiscoverProjectDirsRespectsMaxDepth(t *testing.T) {
	root, mk, write := discoverFixture(t)

	// 深度 1 的项目。
	mk("near/target")
	write("near/Cargo.toml")
	// 深度 4 的项目（d/e/f/g）。
	mk("d/e/f/g/target")
	write("d/e/f/g/Cargo.toml")

	got := discoverProjectDirs(context.Background(), []string{root}, "Cargo.toml", "target", 2)
	if len(got) != 1 || got[0] != filepath.Join(root, "near", "target") {
		t.Fatalf("深度上限 2 时结果不正确: %v", got)
	}
}

// TestDiscoverProjectDirsSkipsMissingRoot 验证不存在的根目录被静默忽略（各平台的常见目录并非都存在）。
func TestDiscoverProjectDirsSkipsMissingRoot(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no-such-dir")
	got := discoverProjectDirs(context.Background(), []string{missing}, "Cargo.toml", "target", 6)
	if len(got) != 0 {
		t.Fatalf("不存在的根目录应返回空结果: %v", got)
	}
}
