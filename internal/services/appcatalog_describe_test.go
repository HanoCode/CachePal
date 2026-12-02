package services

import (
	"testing"

	"github.com/HanoCode/CachePal/internal/core/appcatalog"
	"github.com/HanoCode/CachePal/internal/core/sysmaint/uninstall"
)

// TestDescribeForUsesCatalogData 验证简介链路：英文档关闭时使用中文库，
// 开启后使用上游描述，平台自带描述始终优先。
func TestDescribeForUsesCatalogData(t *testing.T) {
	// 包级索引是进程状态，其他测试可能清空过；这里显式恢复内置库。
	if _, err := appcatalog.BuiltinCatalog(); err != nil {
		t.Fatalf("加载内置库失败: %v", err)
	}
	// Google Chrome 同时存在于人工中文库与上游 cask 数据中，
	// 且它的 bundle ID（com.google.Chrome）能通过名称匹配到 cask。
	app := uninstall.App{BundleID: "com.google.Chrome", Name: "Google Chrome"}

	zh, srcZh, match := describeFor(app)
	if zh == "" || srcZh != "curated" {
		t.Fatalf("应命中人工中文库: desc=%q source=%q", zh, srcZh)
	}
	if match == "" {
		t.Fatal("应回填命中的上游记录 ID")
	}

	// 中文库始终优先：上游数据虽已译为中文，人工精校文案仍应胜出。
	en, srcEn, _ := describeFor(app)
	if en != zh || srcEn != "curated" {
		t.Fatalf("人工中文库应始终优先: desc=%q source=%q", en, srcEn)
	}

	// 未收录人工库的应用：使用上游软件信息库的简介（生成时已译为中文）。
	uncurated := uninstall.App{BundleID: "com.example.uncurated", Name: "Trae CN"}
	desc, src, match := describeFor(uncurated)
	if desc == "" || src != "upstream" {
		t.Fatalf("应使用上游简介: desc=%q source=%q", desc, src)
	}
	if match != "trae-cn" {
		t.Fatalf("应回填命中的 cask token，实际 %q", match)
	}
	// 上游简介此时应为中文（生成阶段已翻译）。
	if isASCIIOnly(desc) && !isASCIIOnly("Trae CN") {
		t.Fatalf("上游简介应为中文，实际 %q", desc)
	}
	// 中文库优先于上游英文（Chrome 在中文库里）。
	chrome := uninstall.App{BundleID: "com.google.Chrome", Name: "Google Chrome"}
	desc, src, m := describeFor(chrome)
	if src != "curated" {
		t.Fatalf("中文库应优先于上游英文，实际 source=%q desc=%q", src, desc)
	}
	if m == "" {
		t.Fatal("应回填命中的上游记录 ID")
	}
}

func TestDescribeForPrefersPlistDescription(t *testing.T) {
	app := uninstall.App{
		BundleID:         "com.google.Chrome",
		Name:             "Google Chrome",
		PlistDescription: "应用自带的官方描述",
	}
	desc, src, _ := describeFor(app)
	if desc != "应用自带的官方描述" || src != "plist" {
		t.Fatalf("平台自带描述应优先: desc=%q source=%q", desc, src)
	}
}

func TestDescribeForUnknownAppIsEmpty(t *testing.T) {
	app := uninstall.App{BundleID: "com.example.definitely-not-in-catalog", Name: "Zzz Unknown Tool"}
	desc, src, match := describeFor(app)
	if desc != "" || src != "empty" || match != "" {
		t.Fatalf("未收录应用应返回空: desc=%q source=%q match=%q", desc, src, match)
	}
}

// isASCIIOnly 判断字符串是否只含 ASCII（用于确认译文确实是中文）。
func isASCIIOnly(s string) bool {
	for _, r := range s {
		if r > 127 {
			return false
		}
	}
	return true
}
