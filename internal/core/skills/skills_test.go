package skills

import (
	"os"
	"path/filepath"
	"testing"
)

// setupDirs 在临时 HOME 下创建技能目录结构。返回 home 路径。
func setupDirs(t *testing.T, home string, dirs map[string]string) {
	t.Helper()
	for dir, content := range dirs {
		full := filepath.Join(home, dir)
		if err := os.MkdirAll(full, 0o755); err != nil {
			t.Fatal(err)
		}
		if content != "" {
			if err := os.WriteFile(filepath.Join(full, "SKILL.md"), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
}

const metaA = "---\nname: alpha\ndescription: A test skill\n---\n\nbody\n"
const metaB = "---\nname: beta\ndescription: B test skill\n---\n\nbody\n"

// 实体目录：识别、元数据解析、大小统计。
func TestScanRealDirs(t *testing.T) {
	home := t.TempDir()
	setupDirs(t, home, map[string]string{
		".claude/skills/alpha": metaA + "payload",
	})

	s, err := Scanner{Dirs: []string{"~/.claude/skills"}, Home: home}.Scan()
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Skills) != 1 {
		t.Fatalf("skills = %d, want 1", len(s.Skills))
	}
	sk := s.Skills[0]
	if sk.Name != "alpha" {
		t.Errorf("name = %q, want alpha", sk.Name)
	}
	if sk.Description != "A test skill" {
		t.Errorf("desc = %q", sk.Description)
	}
	if sk.Link {
		t.Error("real dir flagged as link")
	}
	if sk.SizeBytes == 0 || sk.FileCount == 0 {
		t.Errorf("size = %d files = %d, want > 0", sk.SizeBytes, sk.FileCount)
	}
	if sk.Hash == "" {
		t.Error("hash missing")
	}
	for _, iss := range sk.Issues {
		if iss == IssueNoMeta {
			t.Error("unexpected no_meta issue")
		}
	}
}

// 软链条目：只记录链接本身，目标存在时有效。
func TestScanSymlink(t *testing.T) {
	home := t.TempDir()
	setupDirs(t, home, map[string]string{
		".agents/skills/alpha": metaA,
	})
	// ~/.claude/skills/alpha → ~/.agents/skills/alpha
	linkDir := filepath.Join(home, ".claude", "skills")
	if err := os.MkdirAll(linkDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, ".agents", "skills", "alpha"), filepath.Join(linkDir, "alpha")); err != nil {
		t.Fatal(err)
	}

	s, err := Scanner{Dirs: []string{"~/.agents/skills", "~/.claude/skills"}, Home: home}.Scan()
	if err != nil {
		t.Fatal(err)
	}
	var real, link *Info
	for i := range s.Skills {
		if s.Skills[i].Link {
			link = &s.Skills[i]
		} else {
			real = &s.Skills[i]
		}
	}
	if real == nil || link == nil {
		t.Fatalf("real=%v link=%v", real != nil, link != nil)
	}
	if !link.LinkValid {
		t.Error("valid link reported broken")
	}
	if link.SizeBytes != 0 {
		t.Errorf("link size = %d, want 0 (not following target)", link.SizeBytes)
	}
	if s.TotalBytes != real.SizeBytes {
		t.Errorf("total = %d, want real-only %d", s.TotalBytes, real.SizeBytes)
	}
}

// 失效软链：标记 broken_link。
func TestScanBrokenLink(t *testing.T) {
	home := t.TempDir()
	linkDir := filepath.Join(home, ".claude", "skills")
	if err := os.MkdirAll(linkDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, "gone"), filepath.Join(linkDir, "ghost")); err != nil {
		t.Fatal(err)
	}

	s, err := Scanner{Dirs: []string{"~/.claude/skills"}, Home: home}.Scan()
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Skills) != 1 {
		t.Fatalf("skills = %d, want 1", len(s.Skills))
	}
	sk := s.Skills[0]
	if !sk.Link || sk.LinkValid {
		t.Errorf("link=%v valid=%v, want true/false", sk.Link, sk.LinkValid)
	}
	found := false
	for _, iss := range sk.Issues {
		if iss == IssueBrokenLink {
			found = true
		}
	}
	if !found {
		t.Error("broken_link issue missing")
	}
}

// 缺 SKILL.md：标 no_meta，名称回退目录名。
func TestScanNoMeta(t *testing.T) {
	home := t.TempDir()
	setupDirs(t, home, map[string]string{
		".codex/skills/plain": "",
	})

	s, err := Scanner{Dirs: []string{"~/.codex/skills"}, Home: home}.Scan()
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Skills) != 1 {
		t.Fatalf("skills = %d", len(s.Skills))
	}
	sk := s.Skills[0]
	if sk.Name != "plain" {
		t.Errorf("name = %q, want dir name fallback", sk.Name)
	}
	found := false
	for _, iss := range sk.Issues {
		if iss == IssueNoMeta {
			found = true
		}
	}
	if !found {
		t.Error("no_meta issue missing")
	}
}

// 同名同内容副本：标 duplicate。
func TestDuplicateMarking(t *testing.T) {
	home := t.TempDir()
	setupDirs(t, home, map[string]string{
		".agents/skills/alpha": metaA + "same",
		".claude/skills/alpha": metaA + "same",
	})

	s, err := Scanner{Dirs: []string{"~/.agents/skills", "~/.claude/skills"}, Home: home}.Scan()
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Skills) != 2 {
		t.Fatalf("skills = %d", len(s.Skills))
	}
	for _, sk := range s.Skills {
		found := false
		for _, iss := range sk.Issues {
			if iss == IssueDuplicate {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: duplicate issue missing, issues=%v", sk.Dir, sk.Issues)
		}
	}
}

// 同名不同内容副本：标 diverged，不标 duplicate。
func TestDivergedMarking(t *testing.T) {
	home := t.TempDir()
	setupDirs(t, home, map[string]string{
		".agents/skills/alpha": metaA + "one",
		".claude/skills/alpha": metaA + "two",
	})

	s, err := Scanner{Dirs: []string{"~/.agents/skills", "~/.claude/skills"}, Home: home}.Scan()
	if err != nil {
		t.Fatal(err)
	}
	for _, sk := range s.Skills {
		hasDiverged, hasDup := false, false
		for _, iss := range sk.Issues {
			switch iss {
			case IssueDiverged:
				hasDiverged = true
			case IssueDuplicate:
				hasDup = true
			}
		}
		if !hasDiverged || hasDup {
			t.Errorf("%s: diverged=%v dup=%v", sk.Dir, hasDiverged, hasDup)
		}
	}
}

// 不存在目录静默跳过；隐藏条目与散落文件不算技能。
func TestScanIgnores(t *testing.T) {
	home := t.TempDir()
	setupDirs(t, home, map[string]string{
		".agents/skills/.hidden": metaA,
	})
	// 散落文件
	loose := filepath.Join(home, ".agents", "skills", "loose.txt")
	if err := os.WriteFile(loose, []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}

	s, err := Scanner{Dirs: []string{"~/.agents/skills", "~/.missing/skills"}, Home: home}.Scan()
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Skills) != 0 {
		t.Errorf("skills = %d, want 0", len(s.Skills))
	}
	if len(s.Dirs) != 1 {
		t.Errorf("dirs = %d, want 1 (existing only)", len(s.Dirs))
	}
}

// 软链指向实体目录时，重复判定不把软链算进去（它是引用不是副本）。
func TestSymlinkNotCountedAsDuplicate(t *testing.T) {
	home := t.TempDir()
	setupDirs(t, home, map[string]string{
		".agents/skills/alpha": metaA,
	})
	linkDir := filepath.Join(home, ".claude", "skills")
	if err := os.MkdirAll(linkDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, ".agents", "skills", "alpha"), filepath.Join(linkDir, "alpha")); err != nil {
		t.Fatal(err)
	}

	s, err := Scanner{Dirs: []string{"~/.agents/skills", "~/.claude/skills"}, Home: home}.Scan()
	if err != nil {
		t.Fatal(err)
	}
	for _, sk := range s.Skills {
		for _, iss := range sk.Issues {
			if iss == IssueDuplicate || iss == IssueDiverged {
				t.Errorf("unexpected %s on skill in %s", iss, sk.Dir)
			}
		}
	}
}
