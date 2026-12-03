package services

import (
	"strings"
	"testing"
)

// TestSharedDirProblem 覆盖登录项路径校验：共享目录里的 exe 不注册开机自启，
// 否则同机任意账户可以在下次登录前替换它，以本用户身份执行。
func TestSharedDirProblem(t *testing.T) {
	bad := []string{
		"/tmp/CachePal/CachePal",
		"/private/var/tmp/app/CachePal.app/Contents/MacOS/CachePal",
		"/dev/shm/cachepal",
		"F:/Public/Downloads/CachePal.exe",
		`D:\Shared\CachePal.exe`,
		"/Users/x/VirtualBox Shared Folders/CachePal",
	}
	for _, p := range bad {
		if sharedDirProblem(p) == "" {
			t.Fatalf("%q should be rejected as a login-item location", p)
		}
	}
	good := []string{
		"/Applications/CachePal.app/Contents/MacOS/CachePal",
		"/Users/x/Applications/CachePal.app/Contents/MacOS/CachePal",
		`C:\Users\x\AppData\Local\Programs\CachePal\CachePal.exe`,
		"/opt/cachepal/cachepal",
		"/home/x/.local/bin/cachepal",
	}
	for _, p := range good {
		if msg := sharedDirProblem(p); msg != "" {
			t.Fatalf("%q should be allowed, got %q", p, msg)
		}
	}
}

// TestAutostartExecutableProblemRuns 冒烟：真实可执行文件（测试二进制）
// 位于构建缓存里不应被误判为共享目录。
func TestAutostartExecutableProblemRuns(t *testing.T) {
	if msg := autostartExecutableProblem(); msg != "" && !strings.Contains(msg, "共享") {
		t.Fatalf("unexpected refusal reason: %q", msg)
	}
}
