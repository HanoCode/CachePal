package gitstate

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// gitRepo 在 dir 初始化一个提交过的仓库。git 不可用时跳过测试。
func gitRepo(t *testing.T, dir string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	mustGit(t, dir, "init", "-q")
	mustGit(t, dir, "config", "user.email", "test@example.com")
	mustGit(t, dir, "config", "user.name", "Test")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(t, dir, "add", ".")
	mustGit(t, dir, "commit", "-q", "-m", "init")
}

func mustGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestCleanRepo(t *testing.T) {
	dir := t.TempDir()
	gitRepo(t, dir)

	st := Inspect(dir)
	if !st.IsRepo {
		t.Fatalf("IsRepo = false, err=%q", st.Err)
	}
	if st.Dirty {
		t.Fatalf("fresh commit reported dirty (%d files)", st.DirtyFiles)
	}
	if st.Ahead != 0 {
		t.Fatalf("Ahead = %d, want 0 without upstream", st.Ahead)
	}
	if st.LastCommit == "" || st.IdleDays < 0 {
		t.Fatalf("missing last commit info: %+v", st)
	}
	// 刚提交的仓库仍落在活跃窗口内，属于「需要确认」而不是「有问题」。
	if !st.IsActive() {
		t.Fatalf("a repo committed just now must be active: %+v", st)
	}
	if !st.NeedsReview() {
		t.Fatal("active repo must need review")
	}
}

// 闲置仓库是唯一 verdict=clean 的情形：无改动、无未推送、且超过活跃窗口。
func TestIdleRepoNeedsNoReview(t *testing.T) {
	dir := t.TempDir()
	gitRepo(t, dir)
	// 把最后一次提交改到 30 天前。
	old := time.Now().Add(-30 * 24 * time.Hour).Format(time.RFC3339)
	cmd := exec.Command("git", "-C", dir, "commit", "-q", "--amend", "--no-edit", "--date", old)
	cmd.Env = append(os.Environ(),
		"GIT_COMMITTER_DATE="+old, "GIT_AUTHOR_DATE="+old)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("amend date: %v\n%s", err, out)
	}

	st := Inspect(dir)
	if st.IsActive() {
		t.Fatalf("IdleDays = %d, want outside active window", st.IdleDays)
	}
	if st.NeedsReview() {
		t.Fatalf("idle clean repo should not need review: %+v", st)
	}
}

func TestDirtyTrackedFile(t *testing.T) {
	dir := t.TempDir()
	gitRepo(t, dir)
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}

	st := Inspect(dir)
	if !st.Dirty || st.DirtyFiles != 1 {
		t.Fatalf("want dirty with 1 file, got %+v", st)
	}
	if !st.NeedsReview() {
		t.Fatal("dirty repo must need review")
	}
}

// 未跟踪文件通常是刚生成的构建产物，不能让它把每个项目都判成 dirty。
func TestUntrackedFilesDoNotCount(t *testing.T) {
	dir := t.TempDir()
	gitRepo(t, dir)
	if err := os.WriteFile(filepath.Join(dir, "node_modules.log"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	if st := Inspect(dir); st.Dirty {
		t.Fatalf("untracked file made repo dirty: %+v", st)
	}
}

func TestAheadOfUpstream(t *testing.T) {
	dir := t.TempDir()
	gitRepo(t, dir)

	remote := t.TempDir()
	mustGit(t, remote, "init", "-q", "--bare")
	mustGit(t, dir, "remote", "add", "origin", remote)
	mustGit(t, dir, "push", "-q", "-u", "origin", "HEAD")

	if st := Inspect(dir); st.Ahead != 0 {
		t.Fatalf("Ahead after push = %d, want 0", st.Ahead)
	}

	if err := os.WriteFile(filepath.Join(dir, "b.txt"), []byte("b"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(t, dir, "add", ".")
	mustGit(t, dir, "commit", "-q", "-m", "second")

	st := Inspect(dir)
	if st.Ahead != 1 {
		t.Fatalf("Ahead = %d, want 1", st.Ahead)
	}
	if !st.NeedsReview() {
		t.Fatal("unpushed commit must need review")
	}
}

func TestNotARepo(t *testing.T) {
	dir := t.TempDir()
	st := Inspect(dir)
	if st.IsRepo {
		t.Fatal("temp dir must not be a repo")
	}
	if !st.NeedsReview() {
		t.Fatal("unknown repo state must need review, not be treated as clean")
	}
	if st.Reason() == "" {
		t.Fatal("reason must explain why")
	}
}

func TestInspectorCaches(t *testing.T) {
	dir := t.TempDir()
	gitRepo(t, dir)

	insp := NewInspector()
	first := insp.Inspect(dir)
	// 制造变化后仍然返回缓存值，证明同一流程内不会重复跑 git。
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	second := insp.Inspect(dir)
	if first.Dirty != second.Dirty {
		t.Fatal("Inspector must reuse the first result within one run")
	}
}
