package explain

import "testing"

// TestValidateEndpoint 锁定 AI 端点的协议策略：公网 http 会把 API Key 明文
// 发出去，必须拒绝；回环地址允许 http 以便本地 Ollama / 自建服务。
func TestValidateEndpoint(t *testing.T) {
	ok := []string{
		"http://127.0.0.1:11434",
		"http://localhost:8080/v1",
		"http://[::1]:11434",
		"https://api.example.com/v1",
		"https://api.example.com",
	}
	for _, u := range ok {
		if err := ValidateEndpoint(u); err != nil {
			t.Fatalf("%q should be allowed: %v", u, err)
		}
	}
	bad := []string{
		"",
		"http://api.example.com/v1",
		"ftp://api.example.com",
		"https://user:pass@api.example.com",
		"api.example.com",
		"http://127.0.0.1.evil.com",
		"//api.example.com",
	}
	for _, u := range bad {
		if err := ValidateEndpoint(u); err == nil {
			t.Fatalf("%q must be rejected", u)
		}
	}
}

// TestStreamRefusesInsecureEndpointBeforeSending 保证不安全的端点在发起
// 请求前就被拒绝（而不是发出后再失败），避免 API Key 明文外发。
func TestStreamRefusesInsecureEndpointBeforeSending(t *testing.T) {
	c := &Client{Provider: "openai-compatible", Endpoint: "http://api.example.com", Model: "m", APIKey: "secret"}
	_, _, res := c.ExplainStream(t.Context(), Meta{Name: "x", Kind: "cache", Risk: "safe"}, func(Delta) {})
	if res.Status != StatusConnection {
		t.Fatalf("status = %q, want connection", res.Status)
	}
	if res.Err == "" {
		t.Fatal("expected an explanatory error")
	}
}
