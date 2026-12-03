package explain

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func validStartupExplanation() StartupExplanation {
	return StartupExplanation{
		Function: "登录时启动的数据库服务。", EnableEffect: "登录时运行并占用内存。",
		DisableEffect: "关闭后不会自动运行，程序文件保留。",
		BootImpact:    "可能拖慢登录。", Advice: "建议保留：日常工作依赖它。",
	}
}

func TestValidateStartupExplanation(t *testing.T) {
	if !ValidateStartupExplanation(validStartupExplanation()) {
		t.Fatal("valid explanation must pass")
	}
	bad := validStartupExplanation()
	bad.Advice = "建议保留，打开终端执行 launchctl 操作"
	if ValidateStartupExplanation(bad) {
		t.Fatal("executable instruction must be rejected")
	}
	bad = validStartupExplanation()
	bad.BootImpact = ""
	if ValidateStartupExplanation(bad) {
		t.Fatal("missing field must be rejected")
	}
	bad = validStartupExplanation()
	bad.Advice = strings.Repeat("长", 101)
	if ValidateStartupExplanation(bad) {
		t.Fatal("over-long field must be rejected")
	}
}

func TestValidateStartupOverview(t *testing.T) {
	if !ValidateStartupOverview("共 8 项已启用 5 项，建议复核不常用的后台服务。") {
		t.Fatal("plain qualitative advice must pass")
	}
	if ValidateStartupOverview("建议执行 sudo rm -rf 相关目录") {
		t.Fatal("command must be rejected")
	}
}

func TestStartupMetaHasNoPathOrCommand(t *testing.T) {
	meta := StartupItemMeta{Name: "sh.brew.mysql@8.4", Kind: "后台服务", Source: "user", Heavy: true}
	raw := marshalStartupMeta(meta)
	if strings.Contains(raw, "/") || strings.Contains(raw, "program") || strings.Contains(raw, "argument") {
		t.Fatalf("metadata must not carry path/program/arguments: %s", raw)
	}
}

func TestClientStartupItemDropsCommand(t *testing.T) {
	bad := validStartupExplanation()
	bad.Advice = "建议禁用，打开终端执行 launchctl"
	inner, _ := json.Marshal(bad)
	payload, _ := json.Marshal(map[string]string{"response": string(inner)})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	c := &Client{Provider: "ollama", Endpoint: srv.URL, Model: "test"}
	if _, ok := c.StartupItem(t.Context(), StartupItemMeta{Name: "demo"}); ok {
		t.Fatal("AI response with command must be discarded")
	}
}

func TestClientStartupItemAcceptsCleanAdvice(t *testing.T) {
	good := validStartupExplanation()
	inner, _ := json.Marshal(good)
	payload, _ := json.Marshal(map[string]string{"response": string(inner)})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	c := &Client{Provider: "ollama", Endpoint: srv.URL, Model: "test"}
	e, ok := c.StartupItem(t.Context(), StartupItemMeta{Name: "demo"})
	if !ok || e.Source != "ai" || !strings.Contains(e.Advice, "建议保留") {
		t.Fatalf("clean advice must be kept: %+v ok=%v", e, ok)
	}
}
