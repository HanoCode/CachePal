package services

import "testing"

// TestParseProtocolAction 覆盖 cachepal:// 链接的动作解析，以及无关参数与清理动作的忽略。
func TestParseProtocolAction(t *testing.T) {
	cases := []struct {
		args []string
		want ProtocolAction
	}{
		{[]string{"CachePal.exe"}, ActionNone},
		{[]string{"CachePal.exe", "cachepal://open"}, ActionOpen},
		{[]string{"cachepal://scan"}, ActionScan},
		{[]string{"cachepal://scan/?from=web"}, ActionScan},
		{[]string{"cachepal://clean"}, ActionNone},
		{[]string{"cachepal://"}, ActionNone},
		{[]string{"tray"}, ActionNone},
	}
	for _, c := range cases {
		if got := ParseProtocolAction(c.args); got != c.want {
			t.Errorf("ParseProtocolAction(%v) = %q, want %q", c.args, got, c.want)
		}
	}
}
