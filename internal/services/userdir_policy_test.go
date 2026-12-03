package services

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/HanoCode/CachePal/internal/core/safety"
)

// 授权开关必须真正解除用户目录硬红线：默认策略下 Downloads 不可扫码，
// allowUserDirsCleanup 打开后必须可扫，同时系统树/云盘/凭证仍拒绝。
func TestUserDirCleanupSwitchReachesPolicy(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, d := range []string{"Downloads", "Desktop", "Documents", ".ssh", "Dropbox"} {
		if err := os.MkdirAll(filepath.Join(home, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	strict := &Settings{UserDirsProtected: true, AllowUserDirsCleanup: false}
	strictPolicy := newPolicyForRegistry(nil, strict)
	for _, d := range []string{"Downloads", "Desktop", "Documents"} {
		if err := strictPolicy.Check(filepath.Join(home, d, "x.dmg")); err == nil {
			t.Fatalf("默认策略不应允许 %s 下的文件", d)
		}
	}

	authorized := &Settings{UserDirsProtected: true, AllowUserDirsCleanup: true}
	authorizedPolicy := newPolicyForRegistry(nil, authorized)
	for _, d := range []string{"Downloads", "Desktop", "Documents"} {
		if err := authorizedPolicy.Check(filepath.Join(home, d, "x.dmg")); err != nil {
			t.Fatalf("授权后应允许 %s 下的文件: %v", d, err)
		}
	}

	// 授权不等于放行系统/云盘/凭证目录。
	for _, d := range []string{".ssh", "Dropbox"} {
		if err := authorizedPolicy.Check(filepath.Join(home, d, "secret")); err == nil {
			t.Fatalf("授权后仍应拒绝 %s 下的文件", d)
		}
	}
}

// 关闭「用户目录保护」同样等价于放开用户目录（历史设置语义）。
func TestUserDirProtectionOffAllowsCleanup(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	p := newPolicyForRegistry(nil, &Settings{UserDirsProtected: false, AllowUserDirsCleanup: false})
	if err := p.Check(filepath.Join(home, "Downloads", "x.dmg")); err != nil {
		t.Fatalf("关闭用户目录保护后应允许 Downloads: %v", err)
	}
}

// 「可清理路径白名单」必须传递到扫描/清理策略：允许被全局保护的文件名，
// 但不能绕过凭证红线；白名单外的用户目录仍受保护。
func TestAllowCleanupPathsReachesPolicy(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	allowed := filepath.Join(home, "Library", "Caches", "JetBrains", "Default")
	p := newPolicyForRegistry(nil, &Settings{
		UserDirsProtected: true,
		AllowCleanupPaths: []string{allowed},
	})

	target := filepath.Join(allowed, "config.json")
	if err := p.Check(target); err != nil {
		t.Fatalf("白名单路径应通过 Check: %v", err)
	}
	if verdict, reason := p.Judge(target, time.Time{}); verdict == safety.VerdictDenied {
		t.Fatalf("白名单路径应豁免受保护文件名: %s", reason)
	}
	if err := p.Check(filepath.Join(home, "Downloads", "x.dmg")); err == nil {
		t.Fatal("白名单外的用户目录仍应被保护")
	}
	if err := p.Check(filepath.Join(home, ".ssh", "id_rsa")); err == nil {
		t.Fatal("白名单不能绕过凭证红线")
	}
}
