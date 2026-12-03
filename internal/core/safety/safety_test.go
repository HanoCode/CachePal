package safety

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestJudgeProtectedBasename confirms a credential/config basename is denied
// no matter which directory it sits in. This is the file-name-level deny-list
// that complements the path-level deny-list.
func TestJudgeProtectedBasename(t *testing.T) {
	p := NewPolicy(t.TempDir(), nil, nil, nil, false)
	old := time.Now().Add(-48 * time.Hour) // old enough to pass the recency guard

	for _, name := range []string{".credentials.json", "id_rsa", "auth.json", ".env", "CLAUDE.md"} {
		verdict, reason := p.Judge(filepath.Join("/any/cache/dir", name), old)
		if verdict != VerdictDenied {
			t.Errorf("Judge(%q) = %v, want Denied (reason=%q)", name, verdict, reason)
		}
	}
}

// TestJudgeElectronLoginStateDirs 验证 Electron / 浏览器登录态目录被全局硬拦：
// 即使规则误把它们列为清理目标，safety 也必须拒绝（DESIGN.md §10.2）。
func TestJudgeElectronLoginStateDirs(t *testing.T) {
	p := NewPolicy(t.TempDir(), nil, nil, nil, false)
	old := time.Now().Add(-48 * time.Hour)
	for _, name := range []string{"Local Storage", "IndexedDB", "Session Storage", "Cookies", "local storage", "indexeddb"} {
		verdict, reason := p.Judge(filepath.Join("/any/electron/app", name), old)
		if verdict != VerdictDenied {
			t.Errorf("Judge(%q) = %v, want Denied (reason=%q)", name, verdict, reason)
		}
	}
	// 正常缓存目录仍应放行，避免全局保护误伤。
	if v, reason := p.Judge("/any/electron/app/Cache", old); v != VerdictOK {
		t.Errorf("Judge(Cache) = %v, want OK (reason=%q)", v, reason)
	}
}

// TestJudgeProtectedExtension confirms model-weight extensions are denied.
func TestJudgeProtectedExtension(t *testing.T) {
	p := NewPolicy(t.TempDir(), nil, nil, nil, false)
	old := time.Now().Add(-48 * time.Hour)

	for _, name := range []string{"model.safetensors", "weights.ckpt", "layer.pt", "net.onnx", "llama.gguf"} {
		verdict, reason := p.Judge(filepath.Join("/any/dir", name), old)
		if verdict != VerdictDenied {
			t.Errorf("Judge(%q) = %v, want Denied (reason=%q)", name, verdict, reason)
		}
	}
}

// TestJudgeRecencyNeedsReview confirms a file modified within the 24h recency
// window is NeedsReview (not Denied) — it must not be default-selected, but it
// is still selectable. This is the "user may still be working in it" guard.
func TestJudgeRecencyNeedsReview(t *testing.T) {
	p := NewPolicy(t.TempDir(), nil, nil, nil, false)
	recent := time.Now().Add(-1 * time.Hour)

	verdict, reason := p.Judge("/cache/regenerable.tmp", recent)
	if verdict != VerdictNeedsReview {
		t.Errorf("Judge(recent) = %v, want NeedsReview (reason=%q)", verdict, reason)
	}

	// But the same file, old, is OK.
	old := time.Now().Add(-48 * time.Hour)
	if v, _ := p.Judge("/cache/regenerable.tmp", old); v != VerdictOK {
		t.Errorf("Judge(old) = %v, want OK", v)
	}
}

// TestProtectedNameBeatsRecency confirms a protected basename is Denied even
// if it was modified recently — the hard block wins over the soft guard.
func TestProtectedNameBeatsRecency(t *testing.T) {
	p := NewPolicy(t.TempDir(), nil, nil, nil, false)
	now := time.Now()
	if v, _ := p.Judge("/cache/.env", now); v != VerdictDenied {
		t.Errorf("Judge(recent .env) = %v, want Denied (hard block must win)", v)
	}
}

// TestSymlinkJailBroken confirms the proactive jail check flags an intermediate
// symlink component that would let a path escape its root.
func TestSymlinkJailBroken(t *testing.T) {
	root := t.TempDir()
	// outside is a directory the jail must not allow reaching.
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret")
	if err := os.MkdirAll(secret, 0o755); err != nil {
		t.Fatal(err)
	}
	// cache link points outside the root.
	cache := filepath.Join(root, "cache")
	if err := os.Symlink(outside, cache); err != nil {
		t.Fatal(err)
	}

	p := NewPolicy(root, nil, nil, nil, false)

	broken, err := p.SymlinkJailBroken(root, filepath.Join(cache, "secret"))
	if err != nil {
		t.Fatalf("SymlinkJailBroken: %v", err)
	}
	if !broken {
		t.Error("SymlinkJailBroken = false, want true (intermediate component is a symlink)")
	}

	// A plain path inside root with no symlinks is not broken.
	plain := filepath.Join(root, "plain")
	if err := os.MkdirAll(plain, 0o755); err != nil {
		t.Fatal(err)
	}
	broken, err = p.SymlinkJailBroken(root, plain)
	if err != nil {
		t.Fatalf("SymlinkJailBroken(plain): %v", err)
	}
	if broken {
		t.Error("SymlinkJailBroken(plain) = true, want false")
	}
}

// TestSymlinkJailRejectsOutsideRoot confirms a candidate outside the root is
// rejected with an error, not silently treated as broken or safe.
func TestSymlinkJailRejectsOutsideRoot(t *testing.T) {
	root := t.TempDir()
	other := t.TempDir()
	p := NewPolicy(root, nil, nil, nil, false)
	if _, err := p.SymlinkJailBroken(root, other); err == nil {
		t.Error("SymlinkJailBroken with candidate outside root: want error, got nil")
	}
}

// TestCredentialRedlineFloorIsLoadIndependent 验证凭证路径属于内置硬底线：
// 即使规则库加载失败（policy 无任何规则级保护名单），~/.ssh 等仍被拒绝。
// 回归背景：磁盘空间分析的删除路径曾因 LoadBuiltin 失败 + 降级策略漏掉
// ~/.ssh 而把它移入废纸篓。
func TestCredentialRedlineFloorIsLoadIndependent(t *testing.T) {
	home := "/Users/tester"
	p := NewPolicy(home, nil, nil, nil, false) // 与 newSkillsPolicy 降级路径同参
	for _, target := range []string{
		filepath.Join(home, ".ssh"),
		filepath.Join(home, ".ssh", "id_rsa"),
		filepath.Join(home, ".gnupg"),
		filepath.Join(home, ".config"),
		filepath.Join(home, ".config", "Foo", "cache"),
	} {
		if err := p.CheckAll([]string{target}); err == nil {
			t.Errorf("CheckAll(%q) 应被凭证红线拒绝", target)
		}
	}
	// 临时目录下的普通路径不受影响。
	if err := p.CheckAll([]string{filepath.Join(home, "projects", "demo")}); err != nil {
		t.Errorf("CheckAll(普通路径) 不应拒绝: %v", err)
	}
}

// TestNewPolicyAllowUserDirs 验证安装包清理专用策略只放开用户个人目录，
// 系统/云盘/凭证红线仍拦截；否则默认扫描根目录（Downloads/Desktop）会被全部过滤。
func TestNewPolicyAllowUserDirs(t *testing.T) {
	home := t.TempDir()
	strict := NewPolicy(home, nil, nil, nil, false)
	loose := NewPolicyAllowUserDirs(home, nil, nil, nil, false)

	downloads := filepath.Join(home, "Downloads", "setup.dmg")
	if err := strict.Check(downloads); err == nil {
		t.Fatal("通用策略应拒绝 Downloads 下的文件")
	}
	if err := loose.Check(downloads); err != nil {
		t.Fatalf("安装包策略应允许 Downloads 下的文件: %v", err)
	}

	for _, target := range []string{
		filepath.Join(home, ".ssh", "id_rsa"),
		filepath.Join(home, ".gnupg"),
		filepath.Join(home, ".config", "config.json"),
		filepath.Join(home, "Library", "Mobile Documents", "com~apple~CloudDocs", "Downloads", "a.dmg"),
		"/System/Library/foo",
	} {
		if err := loose.Check(target); err == nil {
			t.Errorf("安装包策略仍应拒绝 %q", target)
		}
	}

	custom := filepath.Join(home, "Downloads", "keep.dmg")
	if err := NewPolicyAllowUserDirs(home, nil, []string{custom}, nil, false).Check(custom); err == nil {
		t.Fatal("用户自定义保护路径应仍然生效")
	}
}

// TestAllowedPathsWhitelist 验证用户显式加入白名单的路径只豁免用户目录
// 红线与受保护文件名/扩展名；凭证红线、未列入白名单的同级路径仍被拒绝。
func TestAllowedPathsWhitelist(t *testing.T) {
	home := t.TempDir()
	allowedDir := filepath.Join(home, "Library", "Caches", "JetBrains", "Default")
	p := NewPolicyWithAllowedPaths(home, nil, nil, nil, []string{allowedDir}, false)

	config := filepath.Join(allowedDir, "config.json")
	if err := p.Check(config); err != nil {
		t.Fatalf("白名单路径应通过 Check: %v", err)
	}
	if verdict, reason := p.Judge(config, time.Time{}); verdict == VerdictDenied {
		t.Fatalf("白名单路径应豁免受保护文件名: %s", reason)
	}
	weight := filepath.Join(allowedDir, "model.safetensors")
	if verdict, reason := p.Judge(weight, time.Time{}); verdict == VerdictDenied {
		t.Fatalf("白名单路径应豁免受保护扩展名: %s", reason)
	}

	sibling := filepath.Join(home, "Library", "Caches", "JetBrains", "Other", "config.json")
	if verdict, _ := p.Judge(sibling, time.Time{}); verdict != VerdictDenied {
		t.Fatal("白名单外的同级路径仍应被受保护文件名拒绝")
	}

	downloads := filepath.Join(home, "Downloads", "setup.dmg")
	if err := p.Check(downloads); err == nil {
		t.Fatal("未列入白名单的用户目录应继续被红线拒绝")
	}
	withDownloads := NewPolicyWithAllowedPaths(home, nil, nil, nil, []string{filepath.Join(home, "Downloads")}, false)
	if err := withDownloads.Check(downloads); err != nil {
		t.Fatalf("列入白名单的用户目录应通过: %v", err)
	}

	withSSH := NewPolicyWithAllowedPaths(home, nil, nil, nil, []string{filepath.Join(home, ".ssh")}, false)
	if err := withSSH.Check(filepath.Join(home, ".ssh", "id_rsa")); err == nil {
		t.Fatal("凭证红线不能被可清理路径白名单绕过")
	}
}
