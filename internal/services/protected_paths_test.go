package services

import (
	"os"
	"path/filepath"
	"testing"
)

// 用户自定义路径白名单发布后，主清理策略与通用策略都必须拒绝该路径及其子路径。
func TestCustomProtectedPathsAppliedToPolicies(t *testing.T) {
	prev := currentProtectedPaths()
	defer publishProtectedPaths(Settings{CustomProtectedPaths: prev})

	dir := t.TempDir()
	target := filepath.Join(dir, "keep", "file.txt")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	st := Settings{CustomProtectedPaths: []string{dir}}
	publishProtectedPaths(st)

	if err := newPolicyFor(&st).Check(target); err == nil {
		t.Fatal("主清理策略未拒绝白名单路径")
	}
	if err := newSkillsPolicy().Check(target); err == nil {
		t.Fatal("通用策略未拒绝白名单路径")
	}
	if err := newSkillsPolicy().Check(filepath.Join(dir+"-other", "file.txt")); err != nil {
		t.Fatalf("白名单外路径被误拒: %v", err)
	}
}

// 安装包清理默认扫描 Downloads；专用策略必须允许该目录下的安装包，
// 同时保留凭证目录等硬红线，避免扫描结果恒为空或误删敏感文件。
func TestInstallerPolicyAllowsUserDownloads(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	policy := newInstallerPolicy()

	target := filepath.Join(home, "Downloads", "cleanzo-0.6.3-arm64.dmg")
	if err := policy.Check(target); err != nil {
		t.Fatalf("安装包策略应允许扫描 Downloads: %v", err)
	}
	if err := policy.Check(filepath.Join(home, ".ssh", "id_rsa")); err == nil {
		t.Fatal("安装包策略仍应拒绝凭证目录")
	}
}
