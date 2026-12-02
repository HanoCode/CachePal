package uninstall

import "testing"

func TestLookupDescription(t *testing.T) {
	tests := []struct {
		name     string
		bundleID string
		appName  string
		plist    string
		want     string
	}{
		{"bundle ID 命中", "com.google.Chrome", "Google Chrome", "", "Google Chrome 网页浏览器，用于访问网站与运行网页应用。"},
		{"名称大小写命中", "", "OBSIDIAN", "", "Obsidian，基于本地 Markdown 文件的知识管理工具。"},
		{"去 .app 后缀命中", "", "Safari.app", "", "Safari 浏览器，macOS 自带的网页浏览器。"},
		{"内置库优先于 plist", "com.google.Chrome", "Google Chrome", "官方英文描述", "Google Chrome 网页浏览器，用于访问网站与运行网页应用。"},
		{"未收录回退 plist", "com.example.unknown", "Unknown App", "  某款工具  ", "某款工具"},
		{"都没有返回空", "com.example.unknown", "Unknown App", "", ""},
		{"AlDente 按 bundle ID", "com.apphousekitchen.aldente-pro", "AIdente", "", "AlDente，MacBook 电池养护工具，可限制充电上限、控制放电并监测电池健康。"},
		{"AlDente 按截图名", "", "AIdente", "", "AlDente，MacBook 电池养护工具，可限制充电上限、控制放电并监测电池健康。"},
		{"Amazon Quick", "com.amazon.QuickWork.mac", "Amazon Quick", "", "AWS 推出的 AI 工作助手桌面版，可连接本地文件、邮件与聊天工具，跨应用整理资料并执行任务。"},
		// ArcZip 已从人工中文库移除（只按名字模糊区分且无官方依据），
		// 未收录时回退到平台描述；这里验证回退行为。
		{"未收录的中文应用回退 plist", "com.maczang.ArcZip", "ArcZip", "解压工具", "解压工具"},
		{"AutoClaw2", "com.zhipuai.autoclaw2", "AutoClaw2", "", "智谱推出的本地 AI 智能体桌面应用（OpenClaw 一键安装包），支持接入 GLM 等模型并可通过飞书远程下达任务。"},
		// 上游软件信息库（cask token）参与中文库查询。
		{"cask 归属后按 token 命中", "com.example.whatever", "AlDente", "", "AlDente，MacBook 电池养护工具，可限制充电上限、控制放电并监测电池健康。"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := LookupDescription(tt.bundleID, tt.appName, tt.plist); got != tt.want {
				t.Fatalf("LookupDescription() = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestResolveDescriptionPriority 验证简介优先级：
// 平台自带描述（PlistDescription）> 人工中文库 > 软件信息库。
func TestResolveDescriptionPriority(t *testing.T) {
	// 平台自带的描述（plist）优先于任何内置库。
	app := App{
		Name:             "Google Chrome",
		BundleID:         "com.google.Chrome",
		PlistDescription: "来自 plist 的描述",
	}
	if got := ResolveDescription(app); got != "来自 plist 的描述" {
		t.Fatalf("平台描述应优先，实际 %q", got)
	}
	// 没有平台描述时用内置库补齐。
	app.PlistDescription = ""
	if got := ResolveDescription(app); got == "" {
		t.Fatal("内置库应补齐简介")
	}
	// 完全未收录、无平台描述时返回空。
	unknown := App{Name: "Zzz Uncurated Tool", BundleID: "com.example.zzz-uncurated"}
	if got := ResolveDescription(unknown); got != "" {
		t.Fatalf("未收录应用应返回空，实际 %q", got)
	}
}
