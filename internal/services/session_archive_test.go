package services

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/HanoCode/CachePal/internal/core/archive"
	"github.com/HanoCode/CachePal/internal/core/rule"
)

// TestSessionArchiveDenyListed 验证归档冷目录进入全局 protected，
// 任何规则（含自定义）都无法扫描/清理归档内容。
// TestArchiveColdRootMatchesDenyList 防止冷存储路径漂移出 deny-list。
func TestArchiveColdRootMatchesDenyList(t *testing.T) {
	home := homeDir()
	if home == "" {
		t.Skip("home dir unavailable")
	}
	got := archiveColdRoot()
	want := filepath.Join(home, ".cachepal", "histories_archived")
	if got != want {
		t.Fatalf("cold root = %q, want %q", got, want)
	}
}

func TestSessionArchiveDenyListed(t *testing.T) {
	reg, err := rule.LoadBuiltin()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, p := range reg.Protected {
		if strings.HasSuffix(p, "histories_archived") {
			found = true
		}
	}
	if !found {
		t.Fatal("~/.cachepal/histories_archived 未进入全局 protected deny-list")
	}
}

// TestArchiveSessionsDoesNotDeleteOriginal 验证归档只做复制+校验，
// 原件仍在磁盘上（删除由 Clean 管线单独负责）。
func TestArchiveSessionsDoesNotDeleteOriginal(t *testing.T) {
	home := t.TempDir()
	old := time.Now().Add(-60 * 24 * time.Hour)
	src := filepath.Join(home, ".claude", "projects", "p", "old.jsonl")
	if err := os.MkdirAll(filepath.Dir(src), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, []byte("session body\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(src, old, old); err != nil {
		t.Fatal(err)
	}

	// 直接测核心 archive 流程（Archive 不删除原件），避免依赖 UserConfigDir。
	dst := archive.ArchivePath(filepath.Join(home, "cold"), "claude", old, src)
	if _, err := archive.Archive(src, dst); err != nil {
		t.Fatalf("archive failed: %v", err)
	}
	if err := archive.Verify(dst); err != nil {
		t.Fatalf("verify failed: %v", err)
	}
	if _, err := os.Stat(src); err != nil {
		t.Fatalf("原件被删除: %v", err)
	}
	if _, err := os.Stat(dst); err != nil {
		t.Fatalf("归档不存在: %v", err)
	}
}
