package elevate

import (
	"runtime"
	"strings"
	"testing"
)

func TestValidateWhitelist(t *testing.T) {
	for _, argv := range [][]string{
		{"DISM", "/Online", "/Cleanup-Image", "/StartComponentCleanup"},
		{"apt-get", "clean"},
		{"journalctl", "--vacuum-time=7d"},
	} {
		if err := Validate(argv); err != nil {
			t.Fatalf("want %v accepted, got %v", argv, err)
		}
	}
	for _, argv := range [][]string{
		{},
		{"rm", "-rf", "/tmp"},
		{"sudo", "apt-get", "clean"},
		{"apt-get", "clean\nrm -rf /"},
	} {
		if err := Validate(argv); err == nil {
			t.Fatalf("want %v rejected", argv)
		}
	}
}

func TestShellQuoteNeutralizesShellMetacharacters(t *testing.T) {
	got := ShellQuote([]string{"apt-get", "clean", "a'b;rm -rf /"})
	want := "'apt-get' 'clean' 'a'\\''b;rm -rf /'"
	if got != want {
		t.Fatalf("shell quote = %q, want %q", got, want)
	}
}

func TestAppleQuoteEscapesBackslashAndQuote(t *testing.T) {
	got := appleQuote(`a\b"c`)
	if !strings.Contains(got, `a\\b`) || !strings.Contains(got, `\"c`) {
		t.Fatalf("apple quote = %q", got)
	}
}

// TestNormalizePinsSystemPath 验证提权前 argv[0] 被归一成系统目录的绝对路径，
// 这样即使 PATH 被污染，以管理员身份运行的仍是系统程序。
func TestNormalizePinsSystemPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 使用 System32 白名单，见 resolveTrustedWindows")
	}
	// 选一个本机一定存在于系统目录、且在提权白名单里的程序。
	name := ""
	for _, candidate := range AllowedExecutables {
		if _, ok := resolveTrusted(candidate); ok {
			name = candidate
			break
		}
	}
	if name == "" {
		t.Skip("本机系统目录里没有任何白名单程序")
	}
	out, err := Normalize([]string{name, "--help"})
	if err != nil {
		t.Fatalf("Normalize(%s): %v", name, err)
	}
	if !strings.HasPrefix(out[0], "/") {
		t.Fatalf("argv[0] = %q, want absolute system path", out[0])
	}
	// 入参不能被就地修改。
	in := []string{name}
	_, _ = Normalize(in)
	if in[0] != name {
		t.Fatal("Normalize must not modify its input")
	}
}

// TestNormalizeRefusesUnknownBinary 系统目录里没有的程序一律拒绝提权。
func TestNormalizeRefusesUnknownBinary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 使用 System32 白名单")
	}
	if _, err := Normalize([]string{"custom-tool"}); err == nil {
		t.Fatal("unknown binary must be refused")
	}
}
