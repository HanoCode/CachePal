package aiagent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// withFakeHome 在临时目录里伪造 ~ 布局，返回 home 路径。
// 同时隔离检测信号：清空 PATH（LookPath 必失败）与全部 DetectEnv 变量，
// 防止测试机真机环境（装了 agent CLI、设了重定向变量）污染判定。
func withFakeHome(t *testing.T, mk map[string]bool) string {
	t.Helper()
	t.Setenv("PATH", t.TempDir())
	for _, v := range []string{
		"CLAUDE_CONFIG_DIR", "CODEX_HOME", "GEMINI_CLI_HOME",
		"QODER_CONFIG_DIR", "QODERCN_CONFIG_DIR",
		"WORKBUDDY_CONFIG_DIR", "CODEBUDDY_CONFIG_DIR",
		"JCODE_HOME", "MINIMAX_DATA_DIR",
	} {
		t.Setenv(v, "")
	}
	home := t.TempDir()
	for rel, isDir := range mk {
		p := filepath.Join(home, rel)
		if isDir {
			if err := os.MkdirAll(p, 0o755); err != nil {
				t.Fatal(err)
			}
		} else {
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, make([]byte, 128), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	return home
}

func TestRegistryShapes(t *testing.T) {
	for _, a := range Registry() {
		if a.Key == "" || a.Name == "" {
			t.Fatalf("agent 缺少 key/name: %+v", a)
		}
		if len(a.DetectPaths) == 0 && !a.CatalogOnly {
			t.Fatalf("agent %s 缺少检测路径", a.Key)
		}
		seen := map[string]bool{}
		for _, tg := range a.Targets {
			if tg.ID == "" || tg.Name == "" || tg.Risk == "" {
				t.Fatalf("agent %s 目标字段缺失: %+v", a.Key, tg)
			}
			if seen[tg.ID] {
				t.Fatalf("agent %s 目标 ID 重复: %s", a.Key, tg.ID)
			}
			seen[tg.ID] = true
			switch tg.Risk {
			case "protected", "sensitive", "regret", "confirm", "safe", "unknown", "measure_only":
			default:
				t.Fatalf("agent %s 目标 %s 风险级别非法: %s", a.Key, tg.ID, tg.Risk)
			}
		}
	}
}

func TestScanInstalledAndMissing(t *testing.T) {
	home := withFakeHome(t, map[string]bool{
		".claude/projects/acme/x.jsonl": false,
		".claude/cache/blob":            false,
		".codex/sessions":               true,
	})

	agents := Registry()
	byKey := map[string]Agent{}
	for _, a := range agents {
		byKey[a.Key] = a
	}

	cs := Scan(home, byKey["claude"])
	if !cs.Installed {
		t.Fatal("claude 应判定为已安装")
	}
	var total int64
	byID := map[string]Item{}
	for _, it := range cs.Items {
		byID[it.TargetID] = it
		total += it.SizeBytes
	}
	if byID["projects"].SizeBytes != 128 {
		t.Fatalf("projects 应测得 128 字节，得到 %d", byID["projects"].SizeBytes)
	}
	if _, ok := byID["shell-snapshots"]; ok {
		t.Fatal("空目录（shell-snapshots，0B）不应上清单")
	}
	if byID["projects"].Risk != "sensitive" {
		t.Fatalf("projects 应为 sensitive，得到 %s", byID["projects"].Risk)
	}
	if total != cs.TotalBytes {
		t.Fatalf("TotalBytes 汇总不一致: %d vs %d", total, cs.TotalBytes)
	}

	// 未安装：条目为空、Installed=false。
	missing := Scan(home, byKey["gemini"])
	if missing.Installed {
		t.Fatal("gemini 未创建目录，不应判定为已安装")
	}
	if len(missing.Items) != 0 {
		t.Fatalf("未安装 agent 不应有条目: %+v", missing.Items)
	}

	// codex 只有 sessions 目录（空目录不计条目），logs glob 无命中。
	cx := Scan(home, byKey["codex"])
	if !cx.Installed {
		t.Fatal("codex 应判定为已安装")
	}
	for _, it := range cx.Items {
		if it.TargetID == "logs" {
			t.Fatal("logs glob 不应命中")
		}
	}
}

func TestScanGlobMergesPaths(t *testing.T) {
	home := withFakeHome(t, map[string]bool{
		".codex/logs_2.sqlite":     false,
		".codex/logs_2.sqlite-wal": false,
		".codex/logs_2.sqlite-shm": false,
	})
	a := Agent{
		Key: "codex", Name: "Codex CLI", DetectPaths: []string{"~/.codex"},
		Targets: []Target{{ID: "logs", Name: "日志数据库", Risk: "confirm", Path: "~/.codex", Glob: "logs_*.sqlite*"}},
	}
	sc := Scan(home, a)
	if len(sc.Items) != 1 {
		t.Fatalf("glob 应合并为一个条目，得到 %d", len(sc.Items))
	}
	it := sc.Items[0]
	if len(it.Paths) != 3 || it.SizeBytes != 3*128 || it.FileCount != 3 {
		t.Fatalf("glob 条目聚合不正确: paths=%d size=%d files=%d", len(it.Paths), it.SizeBytes, it.FileCount)
	}
}

func TestScanSkipsEmptyTargets(t *testing.T) {
	home := withFakeHome(t, map[string]bool{".claude/cache": true})
	a := Agent{
		Key: "claude", Name: "Claude Code", DetectPaths: []string{"~/.claude"},
		Targets: []Target{
			{ID: "cache", Name: "缓存", Risk: "safe", Path: "~/.claude/cache"},
			{ID: "downloads", Name: "下载文件", Risk: "confirm", Path: "~/.claude/downloads"},
		},
	}
	sc := Scan(home, a)
	if len(sc.Items) != 0 {
		t.Fatalf("空目录与缺失目录都不应上清单，得到 %+v", sc.Items)
	}
}

func TestDetectMultiSignal(t *testing.T) {
	// 隔离真机 /Applications（本机装有 Qoder.app 等，会命中 DetectApps）。
	origFindApp := findAppFn
	findAppFn = func(string) string { return "" }
	t.Cleanup(func() { findAppFn = origFindApp })

	home := withFakeHome(t, nil)
	byKey := map[string]Agent{}
	for _, a := range Registry() {
		byKey[a.Key] = a
	}

	// 目录空壳：只剩卸载残留（logs/cache）不算安装。
	ghost := withFakeHome(t, map[string]bool{
		".qoder/logs":  true,
		".qoder/cache": true,
	})
	if Scan(ghost, byKey["qoder"]).Installed {
		t.Fatal("只剩 logs/cache 空壳不应判定为已安装")
	}

	// 技能安装器空壳：只有 skills/ 与 .DS_Store 不算安装。
	skillsOnly := withFakeHome(t, map[string]bool{
		".qoder/skills":    true,
		".qoder/.DS_Store": false,
	})
	if Scan(skillsOnly, byKey["qoder"]).Installed {
		t.Fatal("只有 skills/ 空壳不应判定为已安装")
	}

	// Bin 信号：PATH 上有可执行即算安装（目录不存在）。
	binHome := withFakeHome(t, nil)
	binDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(binDir, "zcode"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "qodercli"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)
	if !Scan(binHome, byKey["zcode"]).Installed {
		t.Fatal("PATH 上有 zcode 应判定为已安装")
	}
	t.Setenv("PATH", t.TempDir())
	if Scan(binHome, byKey["zcode"]).Installed {
		t.Fatal("PATH 上没有 zcode 且目录缺失时不应判定为已安装")
	}

	// 环境变量重定向：DetectEnv 指向存在的目录即算安装。
	envHome := withFakeHome(t, map[string]bool{".custom-claude/config.json": false})
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(envHome, ".custom-claude"))
	if !Scan(home, byKey["claude"]).Installed {
		t.Fatal("CLAUDE_CONFIG_DIR 指向存在目录应判定为已安装")
	}

	// 应用包信号：DetectApps 命中即算安装。
	findAppFn = func(string) string { return "/Applications/Qoder.app" }
	if !Scan(home, byKey["qoder"]).Installed {
		t.Fatal("/Applications 有 Qoder.app 应判定为已安装")
	}
	findAppFn = func(string) string { return "" }

	// 残留空壳 + PATH 命中：仍算安装（bin 是硬证据）。
	t.Setenv("PATH", binDir)
	if !Scan(ghost, byKey["qoder"]).Installed {
		t.Fatal("空壳目录但 bin 存在时应判定为已安装")
	}
}

func TestCatalogCoverage(t *testing.T) {
	byKey := map[string]Agent{}
	for _, a := range Registry() {
		if _, dup := byKey[a.Key]; dup {
			t.Fatalf("注册表 key 重复: %s", a.Key)
		}
		byKey[a.Key] = a
	}
	for _, c := range catalog {
		key := c.Key
		if slug, ok := handmadeSlug[key]; ok {
			_ = slug
		}
		a, ok := byKey[key]
		if !ok {
			// 手写条目的 key 可能与 catalog key 不同（如 claude vs claude-code），
			// 这类由 handmadeSlug 覆盖，找对应的手写条目即可。
			found := false
			for _, ag := range byKey {
				if handmadeSlug[ag.Key] == strings.ReplaceAll(key, "-zh", "") ||
					handmadeSlug[ag.Key] == key {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("目录项 %s 未进入注册表", key)
			}
			continue
		}
		if a.Name != c.Name || a.Desc != c.Desc {
			t.Errorf("目录项 %s 名称/描述未对齐: %s / %s", key, a.Name, a.Desc)
		}
	}
}

func TestCatalogLogos(t *testing.T) {
	if len(catalogLogos) != 260 {
		t.Fatalf("图标映射应有 260 条，实际 %d", len(catalogLogos))
	}
	for _, c := range catalog {
		url, ok := catalogLogos[c.Slug]
		if !ok || !strings.HasPrefix(url, "https://") {
			t.Errorf("目录项 %s 缺少图标 URL", c.Slug)
		}
	}
	for _, a := range Registry() {
		if a.Logo == "" {
			continue
		}
		if _, ok := catalogLogos[a.Logo]; !ok {
			if _, ok := localLogos[a.Logo]; !ok {
				t.Errorf("agent %s 的图标 key %s 不在映射里", a.Key, a.Logo)
			}
		}
	}
	byKey := map[string]Agent{}
	for _, a := range Registry() {
		byKey[a.Key] = a
	}
	for k := range localLogos {
		a, ok := byKey[k]
		if !ok || a.Logo != k {
			t.Errorf("本地图标条目 %s 未挂到注册表", k)
		}
	}
	sc := Scan(t.TempDir(), Agent{Key: "logo-test", Logo: "claude-code"})
	if sc.Logo != "claude-code" {
		t.Errorf("扫描结果未透出图标 key: %s", sc.Logo)
	}
}

func TestNewAgentsDetectAndTargets(t *testing.T) {
	origFindApp := findAppFn
	findAppFn = func(string) string { return "" }
	t.Cleanup(func() { findAppFn = origFindApp })

	home := withFakeHome(t, map[string]bool{
		".config/zed/settings.json":                                      false,
		".openmausbot/bots/b":                                            false,
		".croli/cache/blob":                                              false,
		".croli/logs/x.log":                                              false,
		"Library/Application Support/Croli/acp-transcripts/x":            false,
		"Library/Application Support/Croli/Cache/x":                      false,
		"Library/Application Support/Croli/logs/x.log":                   false,
		"Library/Application Support/@deepseek-ai/dsh-desktop/desktop/x": false,
		"Library/Application Support/@deepseek-ai/dsh-desktop/Cache/x":   false,
		".t3/tools/x":             false,
		".t3/caches/x":            false,
		".t3/userdata/logs/x.log": false,
		"Library/Application Support/t3code-v2/Cache/x": false,
		".kiro/settings/x":      false,
		".kiro/crew/scratch/x":  false,
		".kiro/crew/cache/x":    false,
		".kiro/crew/logs/x.log": false,
		"Library/Application Support/kirocrew-desktop/Cache/x": false,
		".config/devin/cli/x":      false,
		".copilot/session-state/x": false,
		".copilot/logs/x.log":      false,
		".aider-desk/history/x":    false,
	})

	byKey := map[string]Agent{}
	for _, a := range Registry() {
		byKey[a.Key] = a
	}

	for _, k := range []string{
		"zed", "openmausbot", "croli", "devin", "deepseek-harness",
		"t3-code", "kiro", "kirocrew", "github-copilot", "aider",
	} {
		if !Scan(home, byKey[k]).Installed {
			t.Errorf("%s 应判定为已安装", k)
		}
	}

	// 本机无痕迹的工具：目录缺失时不得误报安装。
	for _, k := range []string{
		"comate", "inscode", "joycode", "cline", "roo-code", "kilo-code", "augment", "amp",
	} {
		if Scan(home, byKey[k]).Installed {
			t.Errorf("%s 在目录缺失时不应判定为已安装", k)
		}
	}

	// Croli 同时带 CLI 目标与 Electron 通用目标。
	croli := Scan(home, byKey["croli"])
	ids := map[string]bool{}
	for _, it := range croli.Items {
		ids[it.TargetID] = true
	}
	for _, want := range []string{"cli-cache", "cli-logs", "cache", "logs"} {
		if !ids[want] {
			t.Errorf("croli 缺少目标 %s: %+v", want, ids)
		}
	}
	if croli.TotalBytes <= 0 {
		t.Error("croli 应测到非零大小")
	}
}
