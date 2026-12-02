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
