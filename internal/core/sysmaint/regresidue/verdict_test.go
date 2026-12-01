//go:build !js

package regresidue

import "testing"

func TestDefinitelySafeToDelete(t *testing.T) {
	cases := []struct {
		path string
		want bool
	}{
		{"", false}, // 条件1：空路径
		{`C:\Windows\System32\notepad.exe`, false},   // 条件3：系统目录
		{`C:\Windows\winsxs\x.exe`, false},           // 条件3：winsxs
		{`C:\Program Files\App\rundll32.exe`, false}, // 条件4：系统进程
		{`C:\Program Files\App\svchost.exe`, false},  // 条件4：系统进程
		{`C:\Program Files\GoneApp\app.exe`, true},   // 全过：exe 不存在 + 非系统
	}
	for _, c := range cases {
		if got := DefinitelySafeToDelete(c.path); got != c.want {
			t.Errorf("DefinitelySafeToDelete(%q) = %v, want %v", c.path, got, c.want)
		}
	}
	// 条件2的反面：存在的 exe 不安全。用当前平台真实存在的路径验证
	//（os.Stat 跨平台）：/bin 或 /usr/bin 下的文件在 mac/Linux 都存在。
	if DefinitelySafeToDelete("/bin/sh") {
		t.Error("existing exe must be unsafe (condition 2)")
	}
}

func TestExtractExePath(t *testing.T) {
	cases := []struct{ cmd, want string }{
		{`"C:\Program Files\App\app.exe" "%1"`, `C:\Program Files\App\app.exe`},
		{`C:\Tools\app.exe -flag`, `C:\Tools\app.exe`},
		{`C:\Tools\app.exe,`, `C:\Tools\app.exe`}, // 尾逗号
		{"", ""},
		{`not-an-exe-plain`, ""},
	}
	for _, c := range cases {
		if got := ExtractExePath(c.cmd); got != c.want {
			t.Errorf("ExtractExePath(%q) = %q, want %q", c.cmd, got, c.want)
		}
	}
}

func TestExpandEnvVars(t *testing.T) {
	// 未知变量保留原样（交给文件不存在判定处理）。
	got := ExpandEnvVars(`%UNKNOWNVAR%\app.exe`)
	if got != `%UNKNOWNVAR%\app.exe` {
		t.Errorf("unknown var should be preserved: %q", got)
	}
	// SystemRoot 无环境值时兜底 C:\Windows。
	if got := ExpandEnvVars(`%SystemRoot%\Sys\app.exe`); got != `C:\Windows\Sys\app.exe` {
		t.Errorf("SystemRoot fallback = %q", got)
	}
}
