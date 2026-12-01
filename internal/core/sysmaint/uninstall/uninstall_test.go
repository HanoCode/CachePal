//go:build darwin

package uninstall

import (
	"testing"
)

func TestProtected(t *testing.T) {
	protected := []string{
		"com.apple.finder", "com.apple.dock", "com.apple.Safari",
		"com.1password.1password", "com.tencent.xinWeChat",
	}
	for _, id := range protected {
		if !Protected(id) {
			t.Errorf("%s must be protected", id)
		}
	}
	// 前缀语义：Apple 普通应用（非名单内）不挡。
	if Protected("com.apple.freeform") {
		t.Error("non-core Apple app should not be blanket-protected")
	}
	if Protected("com.example.myapp") {
		t.Error("normal app must not be protected")
	}
	if !Protected("") {
		t.Error("empty bundle ID must be protected (no uninstall for unidentified app)")
	}
}

func TestNameVariants(t *testing.T) {
	// 正常名称：原名 + 去空格。
	v := NameVariants("My Great App")
	if len(v) != 2 || v[0] != "My Great App" || v[1] != "MyGreatApp" {
		t.Errorf("variants = %v", v)
	}
	// 短名称不生成变体。
	if NameVariants("Ab") != nil {
		t.Error("short name must not produce variants")
	}
	// 通用词不生成变体。
	if NameVariants("Updater") != nil {
		t.Error("generic word must not produce variants")
	}
}

func TestExtractPlistString(t *testing.T) {
	xml := "<key>CFBundleIdentifier</key><string>com.example.app</string><key>CFBundleShortVersionString</key><string>1.2.3</string>"
	if got := extractPlistString(xml, "CFBundleIdentifier"); got != "com.example.app" {
		t.Errorf("bundleID = %q", got)
	}
	if got := extractPlistString(xml, "CFBundleShortVersionString"); got != "1.2.3" {
		t.Errorf("version = %q", got)
	}
	if got := extractPlistString(xml, "Missing"); got != "" {
		t.Errorf("missing = %q, want empty", got)
	}
}
