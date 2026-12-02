package mcp

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	coreengine "github.com/HanoCode/CachePal/internal/core/engine"
	"github.com/HanoCode/CachePal/internal/core/rule"
	"github.com/HanoCode/CachePal/internal/core/rulestats"
	"github.com/HanoCode/CachePal/internal/core/scan"
)

// fakeHome 构造一个含超阈值缓存的假 home。generic.toml 的 ~/Library/Caches
// 根阈值为 150MB，这里用稀疏文件把体量撑到 151MB（几乎不占磁盘），
// 避免测试去扫真实用户目录。
func fakeHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	dir := filepath.Join(home, "Library", "Caches", "FakeApp")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	blob := filepath.Join(dir, "blob.bin")
	if err := os.WriteFile(blob, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(blob, 151<<20); err != nil {
		t.Fatal(err)
	}
	return home
}

func newTestServer(t *testing.T) (*Server, *bytes.Buffer) {
	t.Helper()
	eng, err := coreengine.New(fakeHome(t))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	return New(strings.NewReader(""), &out, eng), &out
}

// rpc 发送一行 JSON-RPC 请求并解码单条响应。
func rpc(t *testing.T, s *Server, out *bytes.Buffer, req string) map[string]any {
	t.Helper()
	out.Reset()
	s.handle([]byte(req))
	line := strings.TrimSpace(out.String())
	if line == "" {
		t.Fatalf("no response for %s", req)
	}
	var resp map[string]any
	if err := json.Unmarshal([]byte(line), &resp); err != nil {
		t.Fatalf("bad response %q: %v", line, err)
	}
	return resp
}

// callTool 调用一个工具，返回 structuredContent（失败时返回 isError 文本）。
func callTool(t *testing.T, s *Server, out *bytes.Buffer, name, args string) (map[string]any, string, bool) {
	t.Helper()
	req := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"` + name + `","arguments":` + args + `}}`
	resp := rpc(t, s, out, req)
	result, ok := resp["result"].(map[string]any)
	if !ok {
		t.Fatalf("tools/call %s returned no result: %v", name, resp)
	}
	isErr, _ := result["isError"].(bool)
	if isErr {
		text := firstText(result)
		return nil, text, true
	}
	sc, _ := result["structuredContent"].(map[string]any)
	return sc, "", false
}

func firstText(result map[string]any) string {
	list, _ := result["content"].([]any)
	if len(list) == 0 {
		return ""
	}
	first, _ := list[0].(map[string]any)
	s, _ := first["text"].(string)
	return s
}

func TestInitializeEchoesSupportedVersion(t *testing.T) {
	s, out := newTestServer(t)
	resp := rpc(t, s, out, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`)
	result, ok := resp["result"].(map[string]any)
	if !ok {
		t.Fatalf("no result: %v", resp)
	}
	if got := result["protocolVersion"]; got != "2024-11-05" {
		t.Fatalf("protocolVersion = %v, want echo of client version", got)
	}
	caps, _ := result["capabilities"].(map[string]any)
	if _, ok := caps["tools"]; !ok {
		t.Fatalf("capabilities missing tools: %v", caps)
	}
	if result["instructions"] == "" {
		t.Fatal("instructions must be present: it is the only place the agent learns plan-before-clean")
	}
}

func TestUnknownVersionFallsBackToLatest(t *testing.T) {
	s, out := newTestServer(t)
	resp := rpc(t, s, out, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"1999-01-01"}}`)
	result := resp["result"].(map[string]any)
	if result["protocolVersion"] != protocolVersion {
		t.Fatalf("protocolVersion = %v, want %s", result["protocolVersion"], protocolVersion)
	}
}

func TestToolsListHasSchemas(t *testing.T) {
	s, out := newTestServer(t)
	resp := rpc(t, s, out, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	result := resp["result"].(map[string]any)
	tools, _ := result["tools"].([]any)
	if len(tools) != len(toolHandlers) {
		t.Fatalf("got %d tools, want %d", len(tools), len(toolHandlers))
	}
	for _, raw := range tools {
		tool := raw.(map[string]any)
		name, _ := tool["name"].(string)
		if name == "" {
			t.Fatal("tool without name")
		}
		schema, ok := tool["inputSchema"].(map[string]any)
		if !ok || schema["type"] != "object" {
			t.Fatalf("tool %s has no object inputSchema", name)
		}
		if _, ok := toolHandlers[name]; !ok {
			t.Fatalf("tool %s listed but has no handler", name)
		}
	}
}

func TestNotificationGetsNoResponse(t *testing.T) {
	s, out := newTestServer(t)
	out.Reset()
	s.handle([]byte(`{"jsonrpc":"2.0","method":"notifications/initialized"}`))
	if out.Len() != 0 {
		t.Fatalf("notification produced a response: %q", out.String())
	}
}

func TestUnknownMethodReturnsMethodNotFound(t *testing.T) {
	s, out := newTestServer(t)
	resp := rpc(t, s, out, `{"jsonrpc":"2.0","id":7,"method":"tools/explode"}`)
	errObj, ok := resp["error"].(map[string]any)
	if !ok {
		t.Fatalf("want error, got %v", resp)
	}
	if code := errObj["code"]; code != float64(codeMethodNotFound) {
		t.Fatalf("code = %v, want %d", code, codeMethodNotFound)
	}
}

func TestScanFindsFakeCache(t *testing.T) {
	s, out := newTestServer(t)
	sc, msg, isErr := callTool(t, s, out, "cachepal_scan", `{"scope":["`+s.eng.Home+`"]}`)
	if isErr {
		t.Fatalf("scan failed: %s", msg)
	}
	cands, _ := sc["candidates"].([]any)
	if len(cands) == 0 {
		t.Fatalf("no candidates: %v", sc)
	}
	var found bool
	for _, raw := range cands {
		c := raw.(map[string]any)
		if c["ruleId"] == "generic:Caches" {
			found = true
			if c["sizeBytes"].(float64) < 150<<20 {
				t.Fatalf("sizeBytes = %v, want >= 150MB", c["sizeBytes"])
			}
			if c["risk"] != string(rule.RiskConfirm) {
				t.Fatalf("generic caches risk = %v, want confirm (not silently safe)", c["risk"])
			}
			if c["selectable"] != true {
				t.Fatal("generic caches must be selectable")
			}
		}
	}
	if !found {
		t.Fatalf("generic:Caches not found in %v", cands)
	}
}

func TestPlanIssuesTokenAndExplainsVerdict(t *testing.T) {
	s, out := newTestServer(t)
	sc, msg, isErr := callTool(t, s, out, "cachepal_plan", `{"scope":["`+s.eng.Home+`"],"risks":["confirm"]}`)
	if isErr {
		t.Fatalf("plan failed: %s", msg)
	}
	token, _ := sc["planToken"].(string)
	if token == "" {
		t.Fatalf("no planToken: %v", sc)
	}
	items, _ := sc["items"].([]any)
	if len(items) == 0 {
		t.Fatalf("no plan items: %v", sc)
	}
	item := items[0].(map[string]any)
	if item["verdict"] != "needsReview" {
		t.Fatalf("confirm risk verdict = %v, want needsReview", item["verdict"])
	}
	if item["reason"] == "" {
		t.Fatal("plan item must carry a human-readable reason, not just a risk label")
	}
}

func TestCleanDryRunDeletesNothing(t *testing.T) {
	s, out := newTestServer(t)
	sc, msg, isErr := callTool(t, s, out, "cachepal_clean",
		`{"ruleIds":["generic:Caches"],"scope":["`+s.eng.Home+`"]}`)
	if isErr {
		t.Fatalf("dry run failed: %s", msg)
	}
	if sc["dryRun"] != true {
		t.Fatalf("dryRun = %v, want true when confirm is omitted", sc["dryRun"])
	}
	if _, err := os.Stat(filepath.Join(s.eng.Home, "Library", "Caches", "FakeApp")); err != nil {
		t.Fatalf("dry run removed data: %v", err)
	}
}

func TestCleanWithoutTokenIsRefusedForNonSafe(t *testing.T) {
	s, out := newTestServer(t)
	_, msg, isErr := callTool(t, s, out, "cachepal_clean",
		`{"ruleIds":["generic:Caches"],"confirm":true,"scope":["`+s.eng.Home+`"]}`)
	if !isErr {
		t.Fatal("confirm=true without planToken must be refused for a confirm-risk item")
	}
	if !strings.Contains(msg, "planToken required") {
		t.Fatalf("error = %q, want planToken guidance", msg)
	}
	if _, err := os.Stat(filepath.Join(s.eng.Home, "Library", "Caches", "FakeApp")); err != nil {
		t.Fatalf("refused clean still removed data: %v", err)
	}
}

func TestCleanGate(t *testing.T) {
	s, _ := newTestServer(t)

	safe := scan.Candidate{RuleID: "safe-rule", Risk: rule.RiskSafe, SizeBytes: 10}
	sensitive := scan.Candidate{RuleID: "hist-rule", Risk: rule.RiskSensitive, SizeBytes: 100 << 20}

	if err := s.cleanGate([]scan.Candidate{safe}, "", map[string]int64{"safe-rule": 10}); err != nil {
		t.Fatalf("safe item must not need a token: %v", err)
	}
	if err := s.cleanGate([]scan.Candidate{sensitive}, "", map[string]int64{"hist-rule": 100 << 20}); err == nil {
		t.Fatal("sensitive item without token must be refused")
	}

	token, _ := s.plans.issue([]planItem{{RuleID: "hist-rule", SizeBytes: 100 << 20}})
	if err := s.cleanGate([]scan.Candidate{sensitive}, token, map[string]int64{"hist-rule": 100 << 20}); err != nil {
		t.Fatalf("valid token must be accepted: %v", err)
	}
	// 体量增长 50%：计划已过期，必须重新计划。
	err := s.cleanGate([]scan.Candidate{sensitive}, token, map[string]int64{"hist-rule": 150 << 20})
	if err == nil || !strings.Contains(err.Error(), "stateChanged") {
		t.Fatalf("grown state must be rejected, got %v", err)
	}
	// 项消失同样视为计划失效。
	err = s.cleanGate([]scan.Candidate{sensitive}, token, map[string]int64{})
	if err == nil || !strings.Contains(err.Error(), "stateChanged") {
		t.Fatalf("vanished item must be rejected, got %v", err)
	}
}

func TestExpiredTokenRejected(t *testing.T) {
	store := newPlanStore()
	token, _ := store.issue([]planItem{{RuleID: "x", SizeBytes: 1}})
	rec, ok := store.lookup(token)
	if !ok {
		t.Fatal("fresh token must resolve")
	}
	rec.expires = rec.expires.Add(-time.Hour)
	store.m[token] = rec
	if _, ok := store.lookup(token); ok {
		t.Fatal("expired token must not resolve")
	}
}

func TestExplainUnknownRule(t *testing.T) {
	s, out := newTestServer(t)
	_, msg, isErr := callTool(t, s, out, "cachepal_explain", `{"ruleId":"nope"}`)
	if !isErr {
		t.Fatal("unknown rule must be an error")
	}
	if !strings.Contains(msg, "cachepal_rules") {
		t.Fatalf("error should point at discovery tool, got %q", msg)
	}
}

func TestExplainKnownRuleCarriesRiskMeaning(t *testing.T) {
	s, out := newTestServer(t)
	var id string
	for _, r := range s.eng.Reg.Rules {
		if r.Risk == rule.RiskSafe {
			id = r.ID
			break
		}
	}
	if id == "" {
		t.Skip("no safe rule in registry")
	}
	sc, msg, isErr := callTool(t, s, out, "cachepal_explain", `{"ruleId":"`+id+`"}`)
	if isErr {
		t.Fatalf("explain failed: %s", msg)
	}
	if sc["riskMeaning"] == "" || sc["verdict"] != "clean" {
		t.Fatalf("explain missing meaning/verdict: %v", sc)
	}
}

func TestHistoryIsArrayNotNull(t *testing.T) {
	s, out := newTestServer(t)
	sc, msg, isErr := callTool(t, s, out, "cachepal_history", `{}`)
	if isErr {
		t.Fatalf("history failed: %s", msg)
	}
	if _, ok := sc["scans"].([]any); !ok {
		t.Fatalf("scans must be an array even when empty, got %T", sc["scans"])
	}
	if _, ok := sc["pending"].([]any); !ok {
		t.Fatalf("pending must be an array even when empty, got %T", sc["pending"])
	}
}

func TestRulesLintMode(t *testing.T) {
	s, out := newTestServer(t)
	sc, msg, isErr := callTool(t, s, out, "cachepal_rules", `{"lint":true}`)
	if isErr {
		t.Fatalf("lint failed: %s", msg)
	}
	if sc["total"].(float64) == 0 {
		t.Fatalf("lint reported no rules: %v", sc)
	}
	if _, ok := sc["countsBySeverity"]; !ok {
		t.Fatalf("lint result missing severity counts: %v", sc)
	}
	// 目录模式仍然可用，且与 lint 模式返回不同结构。
	cat, msg, isErr := callTool(t, s, out, "cachepal_rules", `{"risk":"safe"}`)
	if isErr {
		t.Fatalf("catalog failed: %s", msg)
	}
	if _, ok := cat["rules"]; !ok {
		t.Fatalf("catalog missing rules: %v", cat)
	}
}

func TestRulesStatsMode(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := rulestats.Record(time.Now(), []string{"mcp-test-rule"}, map[string]rulestats.Hit{
		"mcp-test-rule": {Name: "Test rule", Bytes: 128, Items: 1},
	}); err != nil {
		t.Fatal(err)
	}
	s, out := newTestServer(t)
	sc, msg, isErr := callTool(t, s, out, "cachepal_rules", `{"stats":true}`)
	if isErr {
		t.Fatalf("stats failed: %s", msg)
	}
	if sc["totalScans"].(float64) != 1 {
		t.Fatalf("stats totalScans=%v", sc["totalScans"])
	}
	rules, ok := sc["rules"].([]any)
	if !ok || len(rules) == 0 {
		t.Fatalf("stats rules missing: %v", sc)
	}
}
