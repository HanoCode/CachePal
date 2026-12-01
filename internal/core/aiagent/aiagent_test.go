package aiagent

import (
	"os"
	"path/filepath"
	"testing"
)

// withFakeHome 在临时目录里伪造 ~ 布局，返回 home 路径。
func withFakeHome(t *testing.T, mk map[string]bool) string {
	t.Helper()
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
		if len(a.DetectPaths) == 0 {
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
