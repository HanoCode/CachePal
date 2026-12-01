package services

import (
	"os"
	"path/filepath"
	"testing"
)

// 建一个带独立 settings 文件的 SkillsService，并把技能目录写入设置。
func newSkillsSvc(t *testing.T, home string, skillDirs []string, skillsManagement bool) *SkillsService {
	t.Helper()
	st := newTestSettings(t)
	saved := st.LoadSettings()
	saved.SkillDirs = skillDirs
	saved.SkillsManagement = skillsManagement
	if msg := st.SaveSettings(saved); msg != "" {
		t.Fatal(msg)
	}
	return &SkillsService{Settings: st}
}

// 设置一个临时技能目录并返回其绝对路径。
// 直接传绝对路径给 Scanner（支持 ~ 与绝对路径两种形式），
// 测试不触碰真实用户主目录。
func setupSkillHome(t *testing.T) (string, string) {
	t.Helper()
	home := t.TempDir()
	dir := filepath.Join(home, ".claude", "skills", "alpha")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: alpha\n---\nbody"), 0o644); err != nil {
		t.Fatal(err)
	}
	return home, filepath.Join(home, ".claude", "skills")
}

// List 返回清单，且路径为绝对路径（供 Trash 校验用）。
func TestSkillsList(t *testing.T) {
	home, rel := setupSkillHome(t)
	svc := newSkillsSvc(t, home, []string{rel}, true)

	list := svc.List()
	if len(list.Skills) != 1 {
		t.Fatalf("skills = %d, want 1", len(list.Skills))
	}
	sk := list.Skills[0]
	if sk.Name != "alpha" {
		t.Errorf("name = %q", sk.Name)
	}
	if sk.Path != filepath.Join(home, ".claude", "skills", "alpha") {
		t.Errorf("path = %q, want absolute", sk.Path)
	}
}

// skillsManagement 关闭时 List 返回空清单。
func TestSkillsListDisabled(t *testing.T) {
	home, rel := setupSkillHome(t)
	svc := newSkillsSvc(t, home, []string{rel}, false)

	list := svc.List()
	if len(list.Skills) != 0 {
		t.Errorf("skills = %d, want 0 when disabled", len(list.Skills))
	}
}

// Trash 拒绝清单外的路径（not-a-skill 防线）。
func TestSkillsTrashRejectsUnknownPath(t *testing.T) {
	home, rel := setupSkillHome(t)
	svc := newSkillsSvc(t, home, []string{rel}, true)
	_ = svc.List()

	outside := filepath.Join(home, ".ssh", "id_ed25519")
	res := svc.Trash([]string{outside})
	if res.DeletedCount != 0 {
		t.Errorf("deleted = %d, want 0", res.DeletedCount)
	}
	if len(res.Items) != 1 || res.Items[0].Status != "skipped" {
		t.Fatalf("items = %+v, want one skipped", res.Items)
	}
}

// Trash 在没有清单时直接失败，不执行删除。
func TestSkillsTrashRequiresList(t *testing.T) {
	svc := &SkillsService{}
	res := svc.Trash([]string{"/tmp/whatever"})
	if res.DeletedCount != 0 || len(res.Items) != 1 || res.Items[0].Status != "failed" {
		t.Errorf("unexpected result: %+v", res)
	}
}

// Undo 未知任务 ID 返回 false。
func TestSkillsUndoUnknownTask(t *testing.T) {
	svc := &SkillsService{}
	if svc.Undo("nonexistent") {
		t.Error("undo of unknown task returned true")
	}
}
