package appcatalog

import (
	"strings"
	"testing"
)

func testCatalog() *Catalog {
	return &Catalog{
		Version: SchemaVersion,
		BuiltAt: "2026-12-02T00:00:00Z",
		Casks: []Cask{
			{Token: "aldente", Name: "AlDente", Apps: []string{"AlDente"}, Desc: "Battery charging limiter", Zap: []string{
				"~/Library/Caches/com.apphousekitchen.aldente-pro",
				"~/Library/Preferences/com.apphousekitchen.aldente-pro.plist",
			}},
			{Token: "visual-studio-code", Name: "Visual Studio Code", Apps: []string{"Visual Studio Code"}, Desc: "Code editor"},
			{Token: "obsidian", Name: "Obsidian", Apps: []string{"Obsidian"}, Desc: "Knowledge base"},
			{Token: "duck", Name: "Duck", Apps: []string{"Duck"}, Desc: "should not substring-match"},
		},
		Winget: []Winget{
			{ID: "Google.Chrome", Name: "Google Chrome", Publisher: "Google LLC", ShortDesc: "Web browser"},
			{ID: "Microsoft.VisualStudioCode", Name: "Microsoft Visual Studio Code", Publisher: "Microsoft Corporation", ShortDesc: "Code editor"},
			{ID: "ByteDance.DingTalk", Name: "钉钉", Publisher: "ByteDance", ShortDesc: "IM"},
			{ID: "Mozilla.Firefox", Name: "Mozilla Firefox", Publisher: "Mozilla", ShortDesc: "Web browser"},
		},
	}
}

func TestLookupDarwin(t *testing.T) {
	SetCatalog(testCatalog())
	defer SetCatalog(nil)

	tests := []struct {
		name     string
		q        Query
		wantID   string
		wantConf MatchConfidence
	}{
		{
			name: "bundle ID 与 token 相等（AlDente 真实场景不会命中，这里验证精确路径）",
			q:    Query{BundleID: "obsidian", AppName: "Something Else"},
			// token 相等优先于名称，说明 bundle ID 级别生效
			wantID: "obsidian", wantConf: ConfidenceExact,
		},
		{
			name:   "app 名归一化相等",
			q:      Query{BundleID: "com.apphousekitchen.aldente-pro", AppName: "AlDente"},
			wantID: "aldente", wantConf: ConfidenceHigh,
		},
		{
			name:   "带 .app 后缀与大小写差异",
			q:      Query{AppName: "visual studio code.app"},
			wantID: "visual-studio-code", wantConf: ConfidenceHigh,
		},
		{
			name:   "短名称不得做包含匹配（防止 duck 误命中）",
			q:      Query{AppName: "duckduckgo"},
			wantID: "", wantConf: ConfidenceNone,
		},
		{
			name:   "未收录应用不返回结果",
			q:      Query{BundleID: "com.example.unknown", AppName: "Unknown App"},
			wantID: "", wantConf: ConfidenceNone,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := Lookup("darwin", tt.q)
			gotID, gotConf := "", ConfidenceNone
			if m != nil {
				gotID, gotConf = m.ID, m.Confidence
			}
			if gotID != tt.wantID || gotConf != tt.wantConf {
				t.Fatalf("Lookup() = (%q, %q), want (%q, %q)", gotID, gotConf, tt.wantID, tt.wantConf)
			}
		})
	}
}

func TestLookupDarwinContainsRequiresUnique(t *testing.T) {
	// 两个 cask 的 app 名都包含 "visual studio"，包含匹配必须放弃而不是猜一个。
	cat := &Catalog{Version: SchemaVersion, Casks: []Cask{
		{Token: "a", Apps: []string{"Visual Studio Code"}, Name: "A"},
		{Token: "b", Apps: []string{"Visual Studio Code Insiders"}, Name: "B"},
	}}
	SetCatalog(cat)
	defer SetCatalog(nil)
	if m := Lookup("darwin", Query{AppName: "visual studio"}); m != nil {
		t.Fatalf("多义包含匹配应返回 nil，实际 %q", m.ID)
	}
}

// TestContainsMatchingRespectsWordBoundaries 复现真实数据上观察到的误配：
// 即便按分词边界，"ClashX" 也包含于 "FlClashX"，"Cursor" 也包含于
// "CursorSense"。名称层面的模糊匹配无法可靠区分变体与不同应用，因此
// 匹配链路刻意不做包含匹配——宁可漏配，不可错配。
func TestContainsMatchingRespectsWordBoundaries(t *testing.T) {
	cat := &Catalog{Version: SchemaVersion, Casks: []Cask{
		{Token: "pluralplay-flclashx", Name: "FlClashX", Apps: []string{"FlClashX"}},
		{Token: "cursorsense", Name: "CursorSense", Apps: []string{"CursorSense"}},
		{Token: "visual-studio-code", Name: "Visual Studio Code", Apps: []string{"Visual Studio Code"}},
		{Token: "cursor", Name: "Cursor", Apps: []string{"Cursor"}},
	}}
	SetCatalog(cat)
	defer SetCatalog(nil)

	// 子串但不是完整名称：不应命中别的应用。
	if m := Lookup("darwin", Query{AppName: "ClashX"}); m != nil {
		t.Fatalf("ClashX 不应命中 %q（名称相近的不同应用）", m.ID)
	}
	// 完整名称精确命中自己的 cask。
	if m := Lookup("darwin", Query{AppName: "Cursor"}); m == nil || m.ID != "cursor" {
		t.Fatalf("Cursor 应精确命中 cursor，实际 %v", m)
	}
	if m := Lookup("darwin", Query{AppName: "CursorSense"}); m == nil || m.ID != "cursorsense" {
		t.Fatalf("CursorSense 应命中 cursorsense，实际 %v", m)
	}
	// 前缀/后缀变体不再自动命中（例如 Insiders 版）。
	if m := Lookup("darwin", Query{AppName: "Visual Studio Code - Insiders"}); m != nil {
		t.Fatalf("未收录的变体不应模糊命中 %q", m.ID)
	}
}

func TestNameTokens(t *testing.T) {
	cases := map[string]string{
		"FlClashX":           "fl clash x",
		"Visual Studio Code": "visual studio code",
		"CursorSense":        "cursor sense",
		"7-Zip":              "7 zip",
		"Node.js":            "node js",
	}
	for in, want := range cases {
		if got := tokenForm(in); got != want {
			t.Errorf("tokenForm(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLookupWindows(t *testing.T) {
	SetCatalog(testCatalog())
	defer SetCatalog(nil)

	tests := []struct {
		name     string
		q        Query
		wantID   string
		wantConf MatchConfidence
	}{
		{"注册表子键名精确匹配", Query{AppName: "任意显示名", RegistryKey: "Google.Chrome"}, "Google.Chrome", ConfidenceExact},
		{"DisplayName 归一化相等", Query{AppName: "google chrome"}, "Google.Chrome", ConfidenceHigh},
		{"中文 DisplayName", Query{AppName: "钉钉"}, "ByteDance.DingTalk", ConfidenceHigh},
		{"发布商 + 名称", Query{AppName: "Visual Studio Code", Publisher: "Microsoft Corporation"}, "Microsoft.VisualStudioCode", ConfidenceHigh},
		// DisplayName 与 PackageName 不一致时，靠名称包含唯一命中。
		{"未收录的变体不模糊命中", Query{AppName: "Firefox Developer Edition"}, "", ConfidenceNone},
		{"未收录", Query{AppName: "Totally Unknown Tool"}, "", ConfidenceNone},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := Lookup("windows", tt.q)
			gotID, gotConf := "", ConfidenceNone
			if m != nil {
				gotID, gotConf = m.ID, m.Confidence
			}
			if gotID != tt.wantID || gotConf != tt.wantConf {
				t.Fatalf("Lookup() = (%q, %q), want (%q, %q)", gotID, gotConf, tt.wantID, tt.wantConf)
			}
		})
	}
}

func TestNormalizeName(t *testing.T) {
	cases := map[string]string{
		"Visual Studio Code": "visualstudiocode",
		"visualstudio.code":  "visualstudiocode",
		"  Google  Chrome  ": "googlechrome",
		"钉钉":                 "钉钉",
		"7-Zip":              "7zip",
	}
	for in, want := range cases {
		if got := normalizeName(in); got != want {
			t.Errorf("normalizeName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCleanZapPath(t *testing.T) {
	keep := []string{
		"~/Library/Caches/com.foo.bar",
		"~/Library/Preferences/com.foo.bar.plist",
		"~/Library/Application Support/AlDente",
		"/Library/LaunchDaemons/com.foo.bar.plist",
	}
	drop := []string{
		"",
		"relative/path",
		"~",
		"/",
		"~/Library/Caches/*",          // 通配符
		"~/Library/Caches/../secrets", // 穿越
		"~/Library/Application Support/com.apple.sharedfilelist/com.apple.LSSharedFileList.ApplicationRecentDocuments/a.sfl2", // 系统共享
		"~/Library/Group Containers/group.com.foo", // 共享容器
		"~/Documents/Project",                      // 用户文档
		"/Users/Shared/Foo",                        // 公共目录
		"~/Library/Caches",                         // 过浅
		"~/Library/Caches/logs",                    // 通用末段
	}
	for _, p := range keep {
		if got := CleanZapPath(p); got == "" {
			t.Errorf("应当保留的路径被丢弃: %q", p)
		}
	}
	for _, p := range drop {
		if got := CleanZapPath(p); got != "" {
			t.Errorf("应当丢弃的路径被保留: %q -> %q", p, got)
		}
	}
}

func TestCleanZapPathNormalizes(t *testing.T) {
	got := CleanZapPath("  ~/Library/Caches/com.foo.bar/  ")
	if got != "~/Library/Caches/com.foo.bar" {
		t.Fatalf("尾斜杠与空白未归一化: %q", got)
	}
	got = CleanZapPath("~/Library/Caches//com.foo.bar")
	if got != "~/Library/Caches/com.foo.bar" {
		t.Fatalf("重复分隔符未折叠: %q", got)
	}
}

func TestDescribe(t *testing.T) {
	SetCatalog(testCatalog())
	defer SetCatalog(nil)

	// 中文库优先于上游英文。
	zh, m := Describe("com.google.chrome", "Google Chrome", DescribeOptions{Platform: "darwin", English: true})
	if !strings.Contains(zh, "网页浏览器") {
		t.Fatalf("中文库未优先生效: %q", zh)
	}
	if m == nil || m.Confidence == ConfidenceNone {
		t.Fatalf("应返回匹配信息")
	}

	// 未命中任何库时回退到平台自带的描述。
	got, _ := Describe("com.example.uncurated", "Uncurated Tool", DescribeOptions{Platform: "darwin", Fallback: "平台描述"})
	if got != "平台描述" {
		t.Fatalf("未命中任何库时应回退平台描述，实际 %q", got)
	}
	// 命中上游记录时使用其简介（生成时已统一译为中文，这里以样本数据验证链路）。
	cat := testCatalog()
	cat.Casks = append(cat.Casks, Cask{Token: "zzz-tool", Name: "Zzz Tool", Apps: []string{"Zzz Tool"}, Desc: "上游简介"})
	SetCatalog(cat)
	got, _ = Describe("com.example.zzz-tool", "Zzz Tool", DescribeOptions{Platform: "darwin"})
	if got != "上游简介" {
		t.Fatalf("应使用上游简介，实际 %q", got)
	}
	// 完全没有命中且有平台描述时仍回退平台描述。
	got, _ = Describe("com.example.zzz-tool", "Zzz Tool", DescribeOptions{Platform: "darwin", Fallback: "平台描述B"})
	if got != "上游简介" {
		t.Fatalf("上游简介应优先于平台描述，实际 %q", got)
	}
	// 完全没有任何数据时返回空。
	got, _ = Describe("com.example.nothing", "Nothing", DescribeOptions{Platform: "darwin"})
	if got != "" {
		t.Fatalf("全部未命中应返回空，实际 %q", got)
	}
}

func TestBuiltinCatalogLoads(t *testing.T) {
	// 注意：本测试可能受同包其他测试的 SetCatalog(nil) 影响，因此单独验证
	// 内置数据文件本身可解析，以及真实数据的规模合理。
	cat, err := BuiltinCatalog()
	if err != nil {
		t.Fatalf("内置库加载失败: %v", err)
	}
	if cat == nil || len(cat.Casks) == 0 || len(cat.Winget) == 0 {
		t.Fatalf("内置库为空")
	}
	if len(cat.Casks) < 3000 {
		t.Fatalf("cask 记录数异常偏少: %d", len(cat.Casks))
	}
	if len(cat.Winget) < 10000 {
		t.Fatalf("winget 记录数异常偏少: %d", len(cat.Winget))
	}
	zap := 0
	for _, c := range cat.Casks {
		zap += len(c.Zap)
	}
	if zap < 10000 {
		t.Fatalf("残留路径异常偏少: %d", zap)
	}
}

func TestSetRemotePackRejectsBadHash(t *testing.T) {
	if _, err := SetRemotePack([]byte("x"), "deadbeef"); err == nil {
		t.Fatal("校验值长度不足时应拒绝")
	}
	if _, err := SetRemotePack([]byte("x"), strings.Repeat("0", 64)); err == nil {
		t.Fatal("哈希不匹配时应拒绝")
	}
}
