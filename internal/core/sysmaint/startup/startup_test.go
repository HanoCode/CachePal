//go:build darwin

package startup

import (
	"os"
	"path/filepath"
	"testing"
)

// writeTempPlist 落一个 plist 文件供 parsePlist 测试。
func writeTempPlist(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.plist")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

const samplePlist = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>com.example.myagent</string>
	<key>RunAtLoad</key>
	<true/>
	<key>ProgramArguments</key>
	<array>
		<string>/usr/local/bin/myagent</string>
		<string>--flag</string>
	</array>
</dict>
</plist>
`

func TestParsePlist(t *testing.T) {
	path := writeTempPlist(t, samplePlist)
	item := parsePlist(path, SourceUser)
	if item.Label != "com.example.myagent" {
		t.Errorf("Label = %q, want com.example.myagent", item.Label)
	}
	if !item.RunAtLoad {
		t.Error("RunAtLoad should be true")
	}
	if item.Program != "/usr/local/bin/myagent" {
		t.Errorf("Program = %q, want first ProgramArguments entry", item.Program)
	}
	// 解析失败（空文件）时 Label 退化为文件名，不 panic。
	bad := writeTempPlist(t, "not a plist")
	item2 := parsePlist(bad, SourceUser)
	if item2.Label != "test" {
		t.Errorf("fallback Label = %q, want test", item2.Label)
	}
}

func TestLockIfSystem(t *testing.T) {
	cases := []struct {
		name      string
		item      Item
		canToggle bool
		apple     bool
	}{
		{"user normal", Item{Source: SourceUser, Program: "/usr/local/bin/app", Label: "com.example.app"}, true, false},
		{"apple prefix", Item{Source: SourceUser, Program: "/usr/bin/foo", Label: "com.apple.helper"}, false, true},
		{"system path program", Item{Source: SourceUser, Program: "/usr/sbin/runtimed", Label: "my.runtime"}, false, true},
		{"system source", Item{Source: SourceSystem, Program: "/Applications/Foo.app/..."}, false, false},
	}
	for _, c := range cases {
		item := c.item
		lockIfSystem(&item)
		if item.CanToggle != c.canToggle {
			t.Errorf("%s: CanToggle = %v, want %v", c.name, item.CanToggle, c.canToggle)
		}
		if item.AppleSystem != c.apple {
			t.Errorf("%s: AppleSystem = %v, want %v", c.name, item.AppleSystem, c.apple)
		}
	}
	// Unknown（launchctl 状态不可得）一律锁定。
	item := Item{Source: SourceUser, Program: "/usr/local/bin/app", Label: "app", Unknown: true}
	lockIfSystem(&item)
	if item.CanToggle {
		t.Error("unknown state must lock toggle (fail-closed)")
	}
}

// Toggle 判定的纯逻辑部分：CanToggle=false 时 Disable/Enable 必须 denied 且不执行命令。
func TestToggleDenyWithoutToggle(t *testing.T) {
	res := Disable(Item{Label: "com.apple.x", CanToggle: false})
	if res.Outcome != ToggleDenied {
		t.Errorf("Disable locked item = %v, want denied", res.Outcome)
	}
	res = Enable(Item{Label: "app", CanToggle: false})
	if res.Outcome != ToggleDenied {
		t.Errorf("Enable locked item = %v, want denied", res.Outcome)
	}
}

func TestXMLValueExtraction(t *testing.T) {
	xml := "<key>Label</key><string>com.foo</string><key>Program</key><string>/bin/x</string>"
	if got := xmlValue(xml, "Label"); got != "com.foo" {
		t.Errorf("Label = %q", got)
	}
	if got := xmlValue(xml, "Program"); got != "/bin/x" {
		t.Errorf("Program = %q", got)
	}
	if got := xmlValue(xml, "Missing"); got != "" {
		t.Errorf("missing key = %q, want empty", got)
	}
}
