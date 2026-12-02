package refcheck

import (
	"os"
	"path/filepath"
	"testing"
)

func TestConfigRefsFindsLineEvidence(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	file := filepath.Join(home, ".zshrc")
	body := "export PATH=/Applications/MyTool.app/Contents/MacOS:$PATH\n# unrelated\nalias tool='mytool'\n"
	if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	refs := ConfigRefs("MyTool", "com.example.mytool")
	if len(refs) != 2 {
		t.Fatalf("期望 2 条引用（第 1、3 行），得到 %#v", refs)
	}
	if refs[0].File != file || refs[0].Line != 1 {
		t.Fatalf("证据应为文件第 1 行，得到 %#v", refs[0])
	}
}

func TestConfigRefsIgnoresShortNames(t *testing.T) {
	refs := ConfigRefs("Ab", "")
	if len(refs) != 0 {
		t.Fatalf("短名称不应产生引用，得到 %#v", refs)
	}
}
