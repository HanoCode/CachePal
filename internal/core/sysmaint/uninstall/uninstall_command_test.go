package uninstall

import (
	"reflect"
	"testing"
)

func TestParseWindowsCommand(t *testing.T) {
	cases := []struct {
		raw  string
		want []string
		ok   bool
	}{
		{`"C:\Program Files\App\unins000.exe" /VERYSILENT`, []string{`C:\Program Files\App\unins000.exe`, "/VERYSILENT"}, true},
		{`C:\Windows\System32\msiexec.exe /I{12345678-1234-1234-1234-123456789012}`, []string{`C:\Windows\System32\msiexec.exe`, "/I{12345678-1234-1234-1234-123456789012}"}, true},
		{`cmd.exe /c del C:\*`, []string{"cmd.exe", "/c", "del", `C:\*`}, true},
		{`"C:\Program Files\a b\uninstall.exe`, nil, false},
		{`C:\Windows\System32\msiexec.exe /I%GUID%`, nil, false},
	}
	for _, c := range cases {
		got, ok := parseWindowsCommand(c.raw)
		if ok != c.ok {
			t.Fatalf("parseWindowsCommand(%q) ok=%v, want %v", c.raw, ok, c.ok)
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Fatalf("parseWindowsCommand(%q) = %#v, want %#v", c.raw, got, c.want)
		}
	}
}

func TestMsiUninstallArgv(t *testing.T) {
	got := msiUninstallArgv([]string{`C:\Windows\System32\msiexec.exe`, `/I{12345678-1234-1234-1234-123456789012}`})
	want := []string{`C:\Windows\System32\msiexec.exe`, `/X{12345678-1234-1234-1234-123456789012}`, "/passive", "/norestart"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("MSI argv = %#v, want %#v", got, want)
	}
	if got := msiUninstallArgv([]string{"msiexec.exe", "/I{nope}"}); got != nil {
		t.Fatalf("非法 GUID 应拒绝: %#v", got)
	}
	if got := msiUninstallArgv([]string{"msiexec.exe", "/qb"}); got != nil {
		t.Fatalf("无 GUID 应拒绝: %#v", got)
	}
}
