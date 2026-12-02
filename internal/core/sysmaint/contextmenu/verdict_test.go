package contextmenu

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestExtractExePathQuotedWithSpaces(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "app.exe")
	if err := os.WriteFile(exe, []byte{0}, 0o600); err != nil {
		t.Fatal(err)
	}
	got := ExtractExePath(`"` + exe + `" "%1"`)
	if got != exe {
		t.Fatalf("quoted path = %q, want %q", got, exe)
	}
}

func TestExtractExePathUnquotedWithSpaces(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "app.exe")
	if err := os.WriteFile(exe, []byte{0}, 0o600); err != nil {
		t.Fatal(err)
	}
	got := ExtractExePath(exe + ` -open "%1"`)
	if got != exe {
		t.Fatalf("unquoted path = %q, want %q", got, exe)
	}
}

func TestExtractExePathLeavesDelegatesUnknown(t *testing.T) {
	for _, cmd := range []string{
		`rundll32.exe shell32.dll,OpenAs_RunDLL %1`,
		`C:\Windows\System32\msiexec.exe /i foo.msi`,
		`regsvr32.exe /s something.dll`,
	} {
		if got := ExtractExePath(cmd); got != "" {
			t.Fatalf("delegate %q should be Unknown, got %q", cmd, got)
		}
	}
}

func TestExtractExePathNeverFabricatesBareCommand(t *testing.T) {
	if got := ExtractExePath("cachepal_no_such_command.exe /silent"); got != "" {
		t.Fatalf("bare unknown command should be Unknown, got %q", got)
	}
}

func TestClassifyExeStatus(t *testing.T) {
	if got := ClassifyExeStatus(""); got != ExeUnknown {
		t.Fatalf("empty = %s, want unknown", got)
	}
	missing := filepath.Join(t.TempDir(), "gone.exe")
	if got := ClassifyExeStatus(missing); got != ExeMissing {
		t.Fatalf("missing = %s, want missing", got)
	}
	exists := filepath.Join(t.TempDir(), "here.exe")
	if err := os.WriteFile(exists, []byte{0}, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := ClassifyExeStatus(exists); got != ExeOK {
		t.Fatalf("existing = %s, want ok", got)
	}
}

func TestExpandEnvVarsKeepsUnknownAndBarePercent(t *testing.T) {
	t.Setenv("CACHEPAL_TEST_VAR", "expanded")
	got := ExpandEnvVars(`%CACHEPAL_TEST_VAR%\a.exe %CACHEPAL_UNDEFINED_VAR% %1`)
	if !strings.Contains(got, `expanded\a.exe`) {
		t.Fatalf("known var not expanded: %q", got)
	}
	if !strings.Contains(got, `%CACHEPAL_UNDEFINED_VAR%`) {
		t.Fatalf("unknown var should stay: %q", got)
	}
	if !strings.Contains(got, `%1`) {
		t.Fatalf("bare percent should stay: %q", got)
	}
}

func TestLooksLikeCLSID(t *testing.T) {
	good := []string{
		"{90AA3A4E-1CBA-4233-B8BB-535773D48449}",
		"  {f81e9010-6ea4-11ce-a7ff-00aa003ca9f6}  ",
	}
	bad := []string{"TortoiseSVN", "{90AA3A4E-1CBA}", ""}
	for _, v := range good {
		if !LooksLikeCLSID(v) {
			t.Fatalf("%q should be CLSID", v)
		}
	}
	for _, v := range bad {
		if LooksLikeCLSID(v) {
			t.Fatalf("%q should not be CLSID", v)
		}
	}
}

func TestHandlerClsid(t *testing.T) {
	const clsid = "{90AA3A4E-1CBA-4233-B8BB-535773D48449}"
	if got := HandlerClsid(clsid, ""); got != clsid {
		t.Fatalf("key name CLSID = %q", got)
	}
	if got := HandlerClsid("TortoiseSVN", clsid); got != clsid {
		t.Fatalf("default value CLSID = %q", got)
	}
	if got := HandlerClsid("TortoiseSVN", "garbage"); got != "" {
		t.Fatalf("unrecognized = %q, want empty", got)
	}
}

func TestIsDeletableSubpath(t *testing.T) {
	allowed := []string{
		`software\classes\*\shell\myapp`,
		`software\classes\directory\shellex\contextmenuhandlers\tortoisesvn`,
	}
	denied := []string{
		`software\microsoft\windows\currentversion\run\evil`,
		`software\classes\*\shell`,
		`software\classes\*\shell\myapp\command`,
		`software\classes\directory\shell\`,
	}
	for _, s := range allowed {
		if !IsDeletableSubpath(s) {
			t.Fatalf("%q should be deletable", s)
		}
	}
	for _, s := range denied {
		if IsDeletableSubpath(s) {
			t.Fatalf("%q must be rejected", s)
		}
	}
}

func TestIsCOMHandlerPath(t *testing.T) {
	if !IsCOMHandlerPath(`SOFTWARE\Classes\*\shellex\ContextMenuHandlers\Foo`) {
		t.Fatal("COM path not recognized")
	}
	if IsCOMHandlerPath(`SOFTWARE\Classes\*\shell\Foo`) {
		t.Fatal("shell path misclassified as COM")
	}
}

func TestScanTargetsMatchDeletableParents(t *testing.T) {
	// 每个扫描位置都必须对应一个可删除父路径，否则「扫得到、删不掉」。
	for _, target := range ScanTargets {
		parent := `software\classes\` + strings.ToLower(target.RelPath) + `\`
		if !IsDeletableSubpath(parent + "probe") {
			t.Fatalf("scan target has no deletable parent: %s", target.RelPath)
		}
	}
}

func TestStatusRank(t *testing.T) {
	if !(StatusRank(ExeMissing) < StatusRank(ExeOK) && StatusRank(ExeOK) < StatusRank(ExeUnknown)) {
		t.Fatalf("rank order wrong: %d %d %d", StatusRank(ExeMissing), StatusRank(ExeOK), StatusRank(ExeUnknown))
	}
}

func TestIsAbsolutePath(t *testing.T) {
	for _, p := range []string{`C:\Program Files\app.exe`, `\\server\share\app.exe`} {
		if !IsAbsolutePath(p) {
			t.Fatalf("%q should be absolute", p)
		}
	}
	for _, p := range []string{`app.exe`, `./app.exe`} {
		if IsAbsolutePath(p) {
			t.Fatalf("%q should not be absolute", p)
		}
	}
	if runtime.GOOS != "windows" {
		t.Skip("ResolveBareModule system dirs are Windows-only")
	}
}
