package executil

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestLookupIgnoresPATH 是核心不变量：查找只在固定系统目录进行，
// PATH 里放一个同名恶意程序也不能被选中。
func TestLookupIgnoresPATH(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 走系统搜索顺序")
	}
	evil := filepath.Join(t.TempDir(), "evil-tool")
	if err := os.WriteFile(evil, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(evil)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	if _, err := Lookup("evil-tool"); err == nil {
		t.Fatal("Lookup must not resolve binaries from PATH")
	}
}

// TestLookupFindsSystemTool 验证系统目录里的工具能被解析成绝对路径。
func TestLookupFindsSystemTool(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 走系统搜索顺序")
	}
	for _, name := range []string{"ps", "sh"} {
		p, err := Lookup(name)
		if err != nil {
			t.Fatalf("Lookup(%q): %v", name, err)
		}
		if !filepath.IsAbs(p) {
			t.Fatalf("Lookup(%q) = %q, want absolute path", name, p)
		}
		if !strings.HasPrefix(p, "/") {
			t.Fatalf("unexpected path %q", p)
		}
	}
}

// TestLookupCaches 验证结果缓存：第二次查找不再探测磁盘。
func TestLookupCaches(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 走系统搜索顺序")
	}
	first, err := Lookup("ps")
	if err != nil {
		t.Fatal(err)
	}
	second, err := Lookup("ps")
	if err != nil || first != second {
		t.Fatalf("cached lookup mismatch: %q vs %q (%v)", first, second, err)
	}
}

// TestRunTimeout 验证超时与 WaitDelay 生效：一个睡很久的子进程会被杀掉。
func TestRunTimeout(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("依赖 sh")
	}
	start := time.Now()
	_, err := Run(context.Background(), 200*time.Millisecond, "sh", "-c", "sleep 5")
	if err == nil {
		t.Fatal("expected timeout error")
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("timeout not enforced, took %s", elapsed)
	}
}

// TestRunMissingTool 找不到工具时返回错误而不是 panic。
func TestRunMissingTool(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 走系统搜索顺序")
	}
	if _, err := Run(context.Background(), time.Second, "definitely-not-a-tool-xyz"); err == nil {
		t.Fatal("expected error for missing tool")
	}
}
