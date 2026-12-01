package explain

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFourPartFields(t *testing.T) {
	fields := FourPart.Fields()
	want := []Field{
		{Key: "what", Label: "是什么"},
		{Key: "purpose", Label: "干什么用"},
		{Key: "risk", Label: "风险"},
		{Key: "keepImpact", Label: "保留影响"},
	}
	if len(fields) != len(want) {
		t.Fatalf("fields = %+v, want 4", fields)
	}
	for i := range want {
		if fields[i] != want[i] {
			t.Fatalf("field[%d] = %+v, want %+v", i, fields[i], want[i])
		}
	}
}

func TestPromptCarriesStructuredMetaAndAdviceBan(t *testing.T) {
	p := FourPart.Prompt(Meta{
		Name: "hf cache", Kind: "model", Risk: "safe", Category: "agent",
		RebuildCost: "重新下载", RebuildCostNote: "约 2GB",
		RequiresNetwork: true, Shared: true, AffectsLoginState: true,
		PostCleanHint: "首次运行会重建",
	})
	for _, want := range []string{
		"重建代价=重新下载", "重建代价说明=约 2GB", "重建需要联网",
		"实际释放空间可能小于显示值", "可能影响登录态", "清理后提示=首次运行会重建",
		"建议清理", "无需保留",
	} {
		if !strings.Contains(p, want) {
			t.Fatalf("prompt missing %q: %s", want, p)
		}
	}
}

func TestValidateRejectsAllExecutionAdvice(t *testing.T) {
	base := Explanation{What: "npm 缓存", Purpose: "保存下载包", Risk: "可重建", KeepImpact: "下次安装重新下载"}
	if !FourPart.Validate(base) {
		t.Fatalf("pure explanation must pass: %+v", base)
	}
	for _, phrase := range executionAdvicePhrases {
		bad := base
		bad.KeepImpact = "后果说明；" + phrase
		if FourPart.Validate(bad) {
			t.Fatalf("advice %q must be rejected", phrase)
		}
	}
	missing := base
	missing.Purpose = ""
	if FourPart.Validate(missing) {
		t.Fatal("missing purpose must be rejected")
	}
}

func TestClientDropsAdviceFromModel(t *testing.T) {
	newServer := func(e Explanation) *httptest.Server {
		inner, _ := json.Marshal(e)
		payload, _ := json.Marshal(map[string]string{"response": string(inner)})
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write(payload)
		}))
	}

	good := Explanation{What: "npm 缓存", Purpose: "保存下载包", Risk: "可重建", KeepImpact: "下次安装重新下载"}
	srv := newServer(good)
	c := &Client{Provider: "ollama", Endpoint: srv.URL, Model: "test"}
	got, ok := c.Explain(context.Background(), Meta{Name: "npm cache"})
	srv.Close()
	if !ok || got.Source != "ai" {
		t.Fatalf("pure explanation should be accepted: %+v ok=%v", got, ok)
	}

	bad := good
	bad.KeepImpact = "建议删除此目录"
	srv = newServer(bad)
	c = &Client{Provider: "ollama", Endpoint: srv.URL, Model: "test"}
	_, ok = c.Explain(context.Background(), Meta{Name: "npm cache"})
	srv.Close()
	if ok {
		t.Fatal("model output with execution advice must be dropped")
	}
}
