package startup

import "testing"

// Windows 启动项切换依赖该校验做 fail-closed；本机可直接验证。
func TestValidRunLabel(t *testing.T) {
	ok := []string{"MyApp", "OneDrive 客户端", "a.b-c_1", " com.example.agent "}
	for _, s := range ok {
		if !validRunLabel(s) {
			t.Errorf("应放行 %q", s)
		}
	}
	bad := []string{"", `sub\key`, `sub/key`, "nul\x00byte", `..\escape`, `C:\path`}
	for _, s := range bad {
		if validRunLabel(s) {
			t.Errorf("应拒绝 %q", s)
		}
	}
}
