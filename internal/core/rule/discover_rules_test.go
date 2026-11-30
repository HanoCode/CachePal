package rule

import "testing"

// TestBuiltinDiscoverRulesValidate 验证发现式规则（如 Rust 的 target/）能通过内置校验，
// 且 discover_* 字段被正确解析。
func TestBuiltinDiscoverRulesValidate(t *testing.T) {
	reg, err := LoadBuiltin()
	if err != nil {
		t.Fatal(err)
	}
	if errs := reg.Validate(); len(errs) > 0 {
		t.Fatalf("内置规则校验失败: %v", errs)
	}
	r := reg.FindRule("rust-target-unix")
	if r == nil {
		t.Fatal("缺少 rust-target-unix 规则")
	}
	if !r.IsDiscovered() || r.DiscoverMarker != "Cargo.toml" || r.DiscoverSubdir != "target" {
		t.Fatalf("发现字段解析不正确: %+v", r)
	}
}
