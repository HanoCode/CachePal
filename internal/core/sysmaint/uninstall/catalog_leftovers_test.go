//go:build darwin

package uninstall

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HanoCode/CachePal/internal/core/appcatalog"
)

// setTestCatalog 装载一份最小软件信息库，测试结束后恢复。
func setTestCatalog(t *testing.T, cat *appcatalog.Catalog) {
	t.Helper()
	appcatalog.SetCatalog(cat)
	t.Cleanup(func() { appcatalog.SetCatalog(nil) })
}

// TestCatalogLeftoversDiscoversZapPaths 验证 P0：上游声明的路径能作为额外
// 残留来源被发现，且遵守家目录边界、存在性判断与默认不勾选规则。
func TestCatalogLeftoversDiscoversZapPaths(t *testing.T) {
	if runtimeGOOS() != "darwin" {
		t.Skip("残留发现的位置推断是 darwin 实现")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)

	// 准备两个真实存在的残留目录和一个不存在的路径。
	// "ZooApp" 放在 Application Support 下：本地推断会同时生成同名"名称变体"
	// 条目，用于验证「本地推断优先、上游声明只补齐本地猜测不到的位置」。
	catalogOnly := filepath.Join(home, "Library", "WebKit", "zzz-zoo-only")
	present := append([]string{catalogOnly},
		filepath.Join(home, "Library", "Application Support", "ZooApp"))
	for _, p := range present {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	setTestCatalog(t, &appcatalog.Catalog{
		Version: appcatalog.SchemaVersion,
		Casks: []appcatalog.Cask{{
			Token: "zooapp",
			Name:  "ZooApp",
			Apps:  []string{"ZooApp"},
			Zap: []string{
				"~/Library/Caches/com.example.zoo",
				"~/Library/Application Support/ZooApp",
				"~/Library/WebKit/zzz-zoo-only",        // 本地推断覆盖不到的位置
				"~/Library/Caches/com.example.missing", // 不存在，不应出现
			},
		}},
	})

	app := App{Name: "ZooApp", BundleID: "com.example.zoo", Path: filepath.Join("/Applications", "ZooApp.app")}
	found := findLeftovers(app, nil)

	got := map[string]Leftover{}
	for _, l := range found {
		got[l.Path] = l
	}

	// 本地推断覆盖不到的路径必须由上游数据补上，且默认不勾选。
	l, ok := got[catalogOnly]
	if !ok {
		t.Fatalf("上游声明的残留未被发现: %s", catalogOnly)
	}
	if l.Kind != CatalogLeftoverKind {
		t.Fatalf("Kind 应为 %q，实际 %q", CatalogLeftoverKind, l.Kind)
	}
	if l.Confidence != "medium" {
		t.Fatalf("上游声明的残留置信度应为 medium，实际 %q", l.Confidence)
	}
	if AutoSelect(l) {
		t.Fatalf("上游声明的残留不应默认勾选: %s", catalogOnly)
	}

	// 本地推断已覆盖的路径保持本地结论（Kind 不是 catalog，仍默认勾选），
	// 说明上游数据只补空白、不覆盖本地判断。
	dup := got[present[1]]
	if dup.Kind == CatalogLeftoverKind {
		t.Fatalf("本地推断已覆盖的路径不应被上游数据改写，实际 Kind=%q", dup.Kind)
	}
	if !AutoSelect(dup) {
		t.Fatal("本地推断的残留应保持默认勾选")
	}

	if _, ok := got[filepath.Join(home, "Library", "Caches", "com.example.missing")]; ok {
		t.Fatal("不存在的路径不应出现在残留清单中")
	}
}

// TestCatalogLeftoversRespectsSiblingInstall 验证兄弟安装位守卫同样作用于
// 上游声明的路径：同一 bundle ID 在别处仍安装时，共享数据一律跳过。
func TestCatalogLeftoversRespectsSiblingInstall(t *testing.T) {
	if runtimeGOOS() != "darwin" {
		t.Skip("残留发现的位置推断是 darwin 实现")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	cache := filepath.Join(home, "Library", "Caches", "com.example.zoo")
	if err := os.MkdirAll(cache, 0o755); err != nil {
		t.Fatal(err)
	}
	setTestCatalog(t, &appcatalog.Catalog{
		Version: appcatalog.SchemaVersion,
		Casks:   []appcatalog.Cask{{Token: "zooapp", Name: "ZooApp", Apps: []string{"ZooApp"}, Zap: []string{"~/Library/Caches/com.example.zoo"}}},
	})

	app := App{Name: "ZooApp", BundleID: "com.example.zoo", Path: "/Applications/ZooApp.app"}
	index := map[string][]string{"com.example.zoo": {"/Applications/ZooApp.app", "/Applications/ZooApp Copy.app"}}
	for _, l := range findLeftovers(app, index) {
		if l.Path == cache {
			t.Fatal("存在兄弟安装位时，上游声明的共享数据不应被发现")
		}
	}
}

// TestAutoSelectKeepsLocalBehavior 验证引入上游数据后，本地推断的残留仍然
// 默认勾选（保持旧交互，不让第三方数据的限制波及既有路径）。
func TestAutoSelectKeepsLocalBehavior(t *testing.T) {
	cases := map[string]bool{
		"bundle":            true,
		"group":             true,
		"name":              true,
		CatalogLeftoverKind: false,
	}
	for kind, want := range cases {
		if got := AutoSelect(Leftover{Kind: kind}); got != want {
			t.Errorf("AutoSelect(%q) = %v, want %v", kind, got, want)
		}
	}
}

// TestEmptyBundleIDMatchesNoGroupContainers 回归：空 bundle ID 时
// strings.Contains(name, "") 恒为 true，会让该应用匹配全部 Group Container
// （含 Apple 系统容器）。空 ID 应用本就不提供卸载，这里要求残留发现整体无输出。
func TestEmptyBundleIDMatchesNoGroupContainers(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	groupDir := filepath.Join(home, "Library", "Group Containers")
	for _, n := range []string{"group.com.apple.FaceTime", "group.com.apple.Journal"} {
		if err := os.MkdirAll(filepath.Join(groupDir, n), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	app := App{Name: "NoBundleID", BundleID: "", Path: "/Applications/NoBundleID.app"}
	for _, l := range findLeftovers(app, nil) {
		if strings.Contains(l.Path, "Group Containers") {
			t.Fatalf("空 bundle ID 不应匹配任何 Group Container，命中 %q", l.Path)
		}
	}
}
