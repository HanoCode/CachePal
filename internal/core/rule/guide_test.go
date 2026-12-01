package rule

import (
	"testing"
)

// TestGuideRejectsShellMetacharacters 验证 guide 与 command 一样禁止 shell 元字符，
// 防止规则文件通过展示字段夹带 shell 字符串。
func TestGuideRejectsShellMetacharacters(t *testing.T) {
	reg := &Registry{Version: 1, Rules: []Rule{{
		ID: "bad-guide", Name: "bad", Risk: RiskMeasureOnly,
		Mode: PathModeContents, Paths: []string{"~/m"},
		Guide: []string{"rm", "x;y"},
	}}}
	found := false
	for _, e := range reg.Validate() {
		if e.Field == "guide" {
			found = true
		}
	}
	if !found {
		t.Error("含 shell 元字符的 guide 应当被校验拒绝")
	}
}

// TestNoPathDeleteRequiresMeasureOnlyGuide 防止规则作者误配禁删项：
// no_path_delete 必须同时是 measure_only 且给出官方命令。
func TestNoPathDeleteRequiresMeasureOnlyGuide(t *testing.T) {
	reg := &Registry{Version: 1, Rules: []Rule{
		{ID: "bad-risk", Name: "bad", Risk: RiskConfirm, NoPathDelete: true, Paths: []string{"~/x"}, Mode: PathModeContents},
		{ID: "no-guide", Name: "bad", Risk: RiskMeasureOnly, NoPathDelete: true, Paths: []string{"~/x"}, Mode: PathModeContents},
	}}
	seen := map[string]bool{}
	for _, e := range reg.Validate() {
		if e.Field == "no_path_delete" {
			seen[e.RuleID] = true
		}
	}
	for _, id := range []string{"bad-risk", "no-guide"} {
		if !seen[id] {
			t.Errorf("误配的 no_path_delete 规则 %q 未被校验拒绝", id)
		}
	}
}

// TestOllamaGuideIsArgv 验证内置 ollama-models 规则声明了展示用的官方命令。
func TestOllamaGuideIsArgv(t *testing.T) {
	reg, err := LoadBuiltin()
	if err != nil {
		t.Fatalf("LoadBuiltin: %v", err)
	}
	r := reg.FindRule("ollama-models")
	if r == nil {
		t.Fatal("ollama-models 规则不存在")
	}
	if len(r.Guide) != 2 || r.Guide[0] != "ollama" || r.Guide[1] != "rm" {
		t.Errorf("ollama-models Guide = %v, want [ollama rm]", r.Guide)
	}
	if !r.Risk.AllowsCommand() {
		// measure_only：Guide 仅展示，不允许自动删除命令
	}
}
