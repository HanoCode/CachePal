package rule

import (
	"strings"
	"testing"
)

// TestHFIncompleteIsGlobConfirm 未完成下载残留：glob 模式、可选（confirm），且只匹配 .incomplete 文件。
func TestHFIncompleteIsGlobConfirm(t *testing.T) {
	reg, err := LoadBuiltin()
	if err != nil {
		t.Fatalf("LoadBuiltin: %v", err)
	}
	r := reg.FindRule("hf-incomplete")
	if r == nil {
		t.Fatal("缺少规则 hf-incomplete")
	}
	if r.Mode != PathModeGlob {
		t.Errorf("mode = %q, want glob", r.Mode)
	}
	if r.Risk != RiskConfirm || !r.Risk.Selectable() {
		t.Errorf("risk = %q, want selectable confirm", r.Risk)
	}
	if r.IsCommandBased() {
		t.Error("hf-incomplete 不得带删除命令")
	}
	for _, p := range r.Paths {
		if !strings.HasSuffix(p, ".incomplete") {
			t.Errorf("路径 %s 应只匹配 .incomplete 残留", p)
		}
	}
}
