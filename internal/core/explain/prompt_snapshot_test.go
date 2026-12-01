package explain

import (
	"strings"
	"testing"
)

// TestPromptSnapshot_Golden verifies the prompt structure stays stable.
// If this fails intentionally, update the expected strings to match the new
// prompt contract, then re-run to confirm.
func TestPromptSnapshot_Golden(t *testing.T) {
	m := AiExplainContext{
		Name: "npm cache", Kind: "cache", Risk: "safe", Category: "devenv",
		SizeMB: 512, ItemCount: 1200, Impact: "可自动再生",
		RebuildCost: "重新下载", RebuildCostNote: "约 2 分钟",
		RequiresNetwork: true, Shared: false, AffectsLoginState: false,
		PostCleanHint: "下次安装时重建",
		AgeDays:       30,
	}
	p := FourPart.Prompt(m)
	mustContain := []string{
		"只输出 JSON",
		"what/purpose/risk/keepImpact",
		"禁止输出「建议清理」",
		"不要执行命令",
		"名称=npm cache",
		"类型=cache",
		"风险=safe",
		"分类=devenv",
		"大小=512MB",
		"文件数=1200",
		"距上次使用=30天",
		"重建代价=重新下载",
		"重建需要联网",
		"清理后提示=下次安装时重建",
		"当前状态：可自动再生缓存",
		"若信息不足，必须明确说明不确定性",
	}
	for _, want := range mustContain {
		if !strings.Contains(p, want) {
			t.Fatalf("prompt snapshot missing %q\n--- prompt ---\n%s", want, p)
		}
	}
	// Must NOT contain execution advice phrases as instructions to do them
	// (the prompt lists them as banned, which is fine — check the ban is present)
	if !strings.Contains(p, "禁止输出") {
		t.Fatal("prompt must contain advice-ban instruction")
	}
}

func TestPromptSnapshot_StateGuidance(t *testing.T) {
	cases := []struct {
		risk     string
		contains string
	}{
		{"protected", "不可选中清理"},
		{"unknown", "不可选中清理"},
		{"sensitive", "敏感数据"},
		{"regret", "可重建但可能带来不便"},
		{"confirm", "删除后果较重"},
		{"safe", "可自动再生缓存"},
		{"measure_only", "仅计量/需二次确认"},
	}
	for _, tc := range cases {
		p := FourPart.Prompt(AiExplainContext{Name: "x", Risk: tc.risk, Kind: "cache"})
		if !strings.Contains(p, tc.contains) {
			t.Fatalf("risk=%s: prompt missing %q", tc.risk, tc.contains)
		}
	}
}

func TestPromptSnapshot_KindGuidance(t *testing.T) {
	cases := []struct {
		kind     string
		contains string
	}{
		{"model", "模型权重"},
		{"session", "会话/历史数据"},
		{"log", "日志"},
	}
	for _, tc := range cases {
		p := FourPart.Prompt(AiExplainContext{Name: "x", Risk: "safe", Kind: tc.kind})
		if !strings.Contains(p, tc.contains) {
			t.Fatalf("kind=%s: prompt missing %q", tc.kind, tc.contains)
		}
	}
}
