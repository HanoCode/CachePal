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
	allowAllForTest(t)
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

// allowAllForTest 在临时目录写入一份「不需要逐条白名单」的用户授权，
// 并让本次会话读到它。用于只验证 token / 风险语义、不关心白名单的用例。
func allowAllForTest(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("CACHEPAL_STATE_DIR", dir)
	t.Setenv(grantNonceEnv, "")
	if _, err := WriteGrant(grantAllowance{Enabled: true}, dir); err != nil {
		t.Fatalf("WriteGrant: %v", err)
	}
}

// TestGrantLifecycle 覆盖授权文件的签名、过期、nonce 绑定与撤销语义：
// 手改文件、过期、会话 nonce 不匹配、删除文件都必须让删除工具失活（fail-closed）。
func TestGrantLifecycle(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CACHEPAL_STATE_DIR", dir)
	t.Setenv(grantNonceEnv, "")

	if _, ok, _ := loadGrant(); ok {
		t.Fatal("no grant file must mean no authorization")
	}
	if _, err := WriteGrant(grantAllowance{Enabled: true}, dir); err != nil {
		t.Fatal(err)
	}
	if _, ok, reason := loadGrant(); !ok {
		t.Fatalf("fresh grant must be valid: %s", reason)
	}

	// 篡改：改动预算字段但保留旧签名，必须被拒绝。
	path := filepath.Join(dir, "mcp-grant.json")
	raw, _ := os.ReadFile(path)
	var a grantAllowance
	_ = json.Unmarshal(raw, &a)
	a.MaxBytes = 1 << 40
	bad, _ := json.Marshal(a)
	_ = os.WriteFile(path, bad, 0o600)
	if _, ok, reason := loadGrant(); ok || !strings.Contains(reason, "签名") {
		t.Fatalf("tampered grant must be rejected, got ok=%v reason=%q", ok, reason)
	}

	// 过期。
	if _, err := WriteGrant(grantAllowance{
		Enabled: true, ExpiresAt: time.Now().UTC().Add(-time.Minute).Format(time.RFC3339),
	}, dir); err != nil {
		t.Fatal(err)
	}
	if _, ok, reason := loadGrant(); ok || !strings.Contains(reason, "过期") {
		t.Fatalf("expired grant must be rejected, got ok=%v reason=%q", ok, reason)
	}

	// 会话 nonce 不匹配：授权存在，但本次会话不是从 GUI 启动的。
	nonce, err := WriteGrant(grantAllowance{Enabled: true}, dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(grantNonceEnv, "different-nonce")
	if _, ok, reason := loadGrant(); ok || !strings.Contains(reason, "nonce") {
		t.Fatalf("nonce mismatch must be rejected, got ok=%v reason=%q", ok, reason)
	}
	t.Setenv(grantNonceEnv, nonce)
	if _, ok, _ := loadGrant(); !ok {
		t.Fatal("matching nonce must be accepted")
	}

	// 撤销。
	if err := RevokeGrant(dir); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := loadGrant(); ok {
		t.Fatal("revoked grant must not authorize anything")
	}
}

// TestCleanHonorsRuleAllowlist 验证 GUI 写入的规则白名单对真实调用生效：
// 名单内的规则可以清理，名单外的规则被拒绝。
func TestCleanHonorsRuleAllowlist(t *testing.T) {
	s, out := newTestServer(t)
	dir := t.TempDir()
	t.Setenv("CACHEPAL_STATE_DIR", dir)
	t.Setenv(grantNonceEnv, "")
	if _, err := WriteGrant(grantAllowance{Enabled: true, RuleAllowlist: []string{"some-other-rule"}}, dir); err != nil {
		t.Fatal(err)
	}
	_, msg, isErr := callTool(t, s, out, "cachepal_clean",
		`{"ruleIds":["generic:Caches"],"confirm":true,"scope":["`+s.eng.Home+`"]}`)
	if !isErr || !strings.Contains(msg, "白名单") {
		t.Fatalf("rule outside the allowlist must be refused, got isErr=%v msg=%q", isErr, msg)
	}
}

func TestCleanGate(t *testing.T) {
	s, _ := newTestServer(t)

	safe := scan.Candidate{RuleID: "safe-rule", Risk: rule.RiskSafe, SizeBytes: 10}
	sensitive := scan.Candidate{RuleID: "hist-rule", Risk: rule.RiskSensitive, SizeBytes: 100 << 20}
	grantAll := grantAllowance{Enabled: true, Version: grantVersion}

	// safe 项也必须带 token：agent 不能凭记忆删除。
	if err := s.cleanGate([]scan.Candidate{safe}, "", map[string]int64{"safe-rule": 10}, grantAll); err == nil ||
		!strings.Contains(err.Error(), "planToken required") {
		t.Fatalf("safe item without token must be refused, got %v", err)
	}
	// 计划必须与「本次扫描实际看到的候选」一致，所以逐场景签发 token。
	// 计划必须与本次扫描完全一致（多出的项也算 stateChanged），因此每场景单独签发。
	safeToken, _ := s.plans.issue([]planItem{{RuleID: "safe-rule", SizeBytes: 10}})
	if err := s.cleanGate([]scan.Candidate{safe}, safeToken, map[string]int64{"safe-rule": 10}, grantAll); err != nil {
		t.Fatalf("safe item with a valid token must be accepted: %v", err)
	}

	// sensitive 项即使在授权范围内也拒绝：需要 GUI 的二次确认。
	sensToken, _ := s.plans.issue([]planItem{{RuleID: "hist-rule", SizeBytes: 100 << 20}})
	err := s.cleanGate([]scan.Candidate{sensitive}, sensToken, map[string]int64{"hist-rule": 100 << 20}, grantAll)
	if err == nil || !strings.Contains(err.Error(), "sensitive") {
		t.Fatalf("sensitive item must be refused over MCP, got %v", err)
	}

	// 更保守的等级（confirm）在授权范围内可以清理。
	confirm := scan.Candidate{RuleID: "safe-rule", Risk: rule.RiskConfirm, SizeBytes: 10}
	confirmToken, _ := s.plans.issue([]planItem{{RuleID: "safe-rule", SizeBytes: 10}})
	if err := s.cleanGate([]scan.Candidate{confirm}, confirmToken, map[string]int64{"safe-rule": 10}, grantAll); err != nil {
		t.Fatalf("confirm item with a valid token must be accepted: %v", err)
	}

	// 计划后存在但本次扫描不再出现的项：视为计划失效，必须重新计划。
	grown, _ := s.plans.issue([]planItem{{RuleID: "safe-rule", SizeBytes: 10}, {RuleID: "gone", SizeBytes: 1}})
	err = s.cleanGate([]scan.Candidate{confirm}, grown, map[string]int64{"safe-rule": 10}, grantAll)
	if err == nil || !strings.Contains(err.Error(), "stateChanged") {
		t.Fatalf("vanished item must be rejected, got %v", err)
	}
	// 体量增长 50%：计划已过期，必须重新计划。
	grownToken, _ := s.plans.issue([]planItem{{RuleID: "safe-rule", SizeBytes: 10}})
	err = s.cleanGate([]scan.Candidate{confirm}, grownToken, map[string]int64{"safe-rule": 10 << 20}, grantAll)
	if err == nil || !strings.Contains(err.Error(), "stateChanged") {
		t.Fatalf("grown state must be rejected, got %v", err)
	}

	// 规则白名单：不在名单里的规则拒绝。
	scoped := grantAllowance{Enabled: true, Version: grantVersion, RuleAllowlist: []string{"other-rule"}}
	if err := s.cleanGate([]scan.Candidate{confirm}, confirmToken, map[string]int64{"safe-rule": 10}, scoped); err == nil {
		t.Fatal("rule outside the user allowlist must be refused")
	}

	// 体积预算：超过单次上限拒绝。
	tiny := grantAllowance{Enabled: true, Version: grantVersion, MaxBytes: 1 << 10}
	big := scan.Candidate{RuleID: "safe-rule", Risk: rule.RiskConfirm, SizeBytes: 2 << 20}
	bigToken, _ := s.plans.issue([]planItem{{RuleID: "safe-rule", SizeBytes: 2 << 20}})
	if err := s.cleanGate([]scan.Candidate{big}, bigToken, map[string]int64{"safe-rule": 2 << 20}, tiny); err == nil {
		t.Fatal("clean exceeding the byte budget must be refused")
	}
}

// TestCleanRequiresUserGrant 验证默认（没有 GUI 授权）时删除工具整体不可用，
// 且 dry-run 仍然可用——预览是只读的，不需要授权。
func TestCleanRequiresUserGrant(t *testing.T) {
	s, out := newTestServer(t)
	// 没有任何授权文件：模拟「用户从未在 GUI 中开启 MCP 删除权限」。
	t.Setenv(grantNonceEnv, "")
	t.Setenv("CACHEPAL_STATE_DIR", t.TempDir())

	_, msg, isErr := callTool(t, s, out, "cachepal_clean",
		`{"ruleIds":["generic:Caches"],"confirm":true,"scope":["`+s.eng.Home+`"]}`)
	if !isErr {
		t.Fatal("confirm=true without a user grant must be refused")
	}
	if !strings.Contains(msg, "AI 接入") {
		t.Fatalf("error should point at the GUI grant panel, got %q", msg)
	}
	if _, err := os.Stat(filepath.Join(s.eng.Home, "Library", "Caches", "FakeApp")); err != nil {
		t.Fatalf("refused clean still removed data: %v", err)
	}

	// dry-run 不受授权影响。
	_, _, isErr = callTool(t, s, out, "cachepal_clean",
		`{"ruleIds":["generic:Caches"],"scope":["`+s.eng.Home+`"]}`)
	if isErr {
		t.Fatal("dry run must not require a user grant")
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
