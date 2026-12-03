// Package explain produces four-part explanations (what / purpose / risk /
// keep impact) for cleanup candidates. It is strictly display-only: nothing
// here can change a risk, a selection, or a path.
//
// The rule-based source is free and always available. The optional AI source
// talks to a locally authorised Ollama / OpenAI-compatible endpoint, sends
// METADATA ONLY (never file contents), and falls back silently on any failure.
package explain

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Explanation is the four-element description shown in the UI.
type Explanation struct {
	What       string `json:"what"`
	Purpose    string `json:"purpose"`
	Risk       string `json:"risk"`
	KeepImpact string `json:"keepImpact"`
	Source     string `json:"source"` // "rule" | "ai"
}

// Status describes the outcome of an AI explanation attempt.
type Status string

const (
	StatusOK              Status = "ok"
	StatusRuleFallback    Status = "rule_fallback"
	StatusNotConfigured   Status = "not_configured"
	StatusTimeout         Status = "timeout"
	StatusQuota           Status = "quota"
	StatusConnection      Status = "connection"
	StatusInvalidResponse Status = "invalid_response"
	StatusEmptyResponse   Status = "empty_response"
	StatusCancelled       Status = "cancelled"
	StatusUnknown         Status = "unknown"
)

// Result is the outcome of an AI explanation attempt, including status for UI.
type Result struct {
	Explanation Explanation
	Status      Status
	Err         string // short, non-sensitive; safe for display
}

// AiExplainContext is the only information sent to an AI provider.
// It is metadata-only: fields come from core scan/rule results and MUST NOT
// include file contents, code snippets, raw paths, or any executable payload.
// Frontend must not supplement this context with filesystem facts.
//
// Alias Meta is kept for backward compatibility within the explain package.
type AiExplainContext struct {
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Risk      string `json:"risk"`
	Category  string `json:"category"`
	SizeMB    int64  `json:"sizeMB"`
	ItemCount int    `json:"itemCount"`
	Impact    string `json:"impact"`
	AgeDays   int64  `json:"ageDays"`

	// Structured impact metadata (design-baseline §2.2). All are metadata —
	// never file contents — so they are safe to include in AI prompts.
	RebuildCost       string `json:"rebuildCost,omitempty"`
	RebuildCostNote   string `json:"rebuildCostNote,omitempty"`
	RequiresNetwork   bool   `json:"requiresNetwork,omitempty"`
	Shared            bool   `json:"shared,omitempty"`
	AffectsLoginState bool   `json:"affectsLoginState,omitempty"`
	PostCleanHint     string `json:"postCleanHint,omitempty"`
}

// Meta is an alias for AiExplainContext. Prefer AiExplainContext in new code.
type Meta = AiExplainContext

// FromRule builds the rule-based fallback. It reuses the rule's Impact text
// as the "keep impact" so every builtin rule gets a four-part explanation
// without editing 90 TOML files.
func FromRule(m AiExplainContext) Explanation {
	what := fmt.Sprintf("%s（%s）", m.Name, kindLabel(m.Kind))
	purpose := "应用运行时生成的缓存或本地数据。"
	switch m.Kind {
	case "session":
		purpose = "保存本地会话历史与上下文。"
	case "snapshot":
		purpose = "保存环境快照，用于回滚。"
	case "version":
		purpose = "保存旧版本或更新前的备份。"
	case "log":
		purpose = "记录运行日志与诊断信息。"
	case "model":
		purpose = "保存本地模型权重。"
	}
	risk := "删除后不可恢复；已优先移入回收站，可在历史中撤销。"
	if m.AgeDays >= 0 && m.AgeDays < 1 {
		risk = "最近 24 小时内有修改，默认不勾选。"
	}

	// §2.2 output口径: "可释放 X，代价：…" — append structured costs to the
	// rule's own Impact text instead of replacing it, so existing rules keep
	// their wording and stay backwards compatible.
	keep := m.Impact
	var costs []string
	if m.RebuildCost != "" {
		cost := "重建代价：" + m.RebuildCost
		if m.RebuildCostNote != "" {
			cost += "（" + m.RebuildCostNote + "）"
		}
		costs = append(costs, cost)
	}
	if m.RequiresNetwork {
		costs = append(costs, "重建需要联网")
	}
	if m.Shared {
		costs = append(costs, "与其他工具共享，实际释放空间可能小于显示值")
	}
	if m.AffectsLoginState {
		costs = append(costs, "可能影响登录态")
	}
	if m.PostCleanHint != "" {
		costs = append(costs, "重建提示："+m.PostCleanHint)
	}
	if len(costs) > 0 {
		if keep != "" {
			keep += "；"
		}
		keep += "代价：" + strings.Join(costs, "；") + "。"
	}
	return Explanation{
		What:       what,
		Purpose:    purpose,
		Risk:       risk,
		KeepImpact: keep,
		Source:     "rule",
	}
}

func kindLabel(kind string) string {
	switch kind {
	case "cache", "depcache":
		return "缓存"
	case "session":
		return "会话数据"
	case "snapshot":
		return "快照"
	case "version":
		return "旧版本"
	case "log":
		return "日志"
	case "model":
		return "模型权重"
	default:
		return "本地数据"
	}
}

// Header is one custom request header appended to AI calls.
// Values may contain {uuid}/{timestamp} placeholders, expanded once per request.
type Header struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Client calls a local or remote model to enrich explanations. It is read-only
// and sends metadata only. On any error it returns ok=false so callers can use
// the rule-based text. Temperature/MaxTokens nil = provider default: the field
// is omitted from the request body entirely (mangodisk transport semantics).
type Client struct {
	Provider    string // ollama | openai-compatible
	Endpoint    string
	Model       string
	APIKey      string // 可选；仅发送到用户配置的 endpoint
	Reasoning   string // default | disabled（空 = default）
	Temperature *float64
	MaxTokens   *int
	Timeout     time.Duration
	Headers     []Header
}

// applyCommonBody removed in favor of inline body construction.

func (c *Client) reasoningDisabled() bool {
	return c.Reasoning == "disabled"
}

// expandHeaderValue expands {uuid}/{timestamp} placeholders once per request.
func expandHeaderValue(v string, now time.Time, uuid string) string {
	v = strings.ReplaceAll(v, "{uuid}", uuid)
	v = strings.ReplaceAll(v, "{timestamp}", strconv.FormatInt(now.UnixMilli(), 10))
	return v
}

// Explain asks the local model for four short plain-text fields. Output is
// validated and length-capped; malformed JSON is discarded.
func (c *Client) Explain(ctx context.Context, m Meta) (Explanation, bool) {
	if c == nil || c.Model == "" {
		return Explanation{}, false
	}
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = 8 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	prompt := FourPart.Prompt(m)
	temperature := c.Temperature
	maxTokens := c.MaxTokens

	var payload []byte
	var err error
	switch c.Provider {
	case "openai-compatible":
		body := map[string]any{
			"model":  c.Model,
			"stream": false,
			"messages": []map[string]string{
				{"role": "system", "content": "你是 CachePal 的缓存解释助手。只解释事实、风险和保留影响，不给清理建议，不输出可执行命令。"},
				{"role": "user", "content": prompt},
			},
		}
		if temperature != nil {
			body["temperature"] = *temperature
		}
		if maxTokens != nil {
			body["max_tokens"] = *maxTokens
		}
		if c.reasoningDisabled() {
			body["thinking"] = map[string]string{"type": "disabled"}
			body["enable_thinking"] = false
		}
		payload, err = json.Marshal(body)
	default: // ollama
		options := map[string]any{}
		if temperature != nil {
			options["temperature"] = *temperature
		}
		if maxTokens != nil {
			options["num_predict"] = *maxTokens
		}
		body := map[string]any{
			"model":   c.Model,
			"prompt":  prompt,
			"stream":  false,
			"format":  "json",
			"options": options,
		}
		payload, err = json.Marshal(body)
	}
	if err != nil {
		return Explanation{}, false
	}
	url := strings.TrimRight(c.Endpoint, "/")
	if c.Provider != "openai-compatible" {
		url += "/api/generate"
	} else {
		url += "/v1/chat/completions"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return Explanation{}, false
	}
	req.Header.Set("Content-Type", "application/json")
	if strings.TrimSpace(c.APIKey) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(c.APIKey))
	}
	for _, h := range c.Headers {
		name := strings.TrimSpace(h.Name)
		if name == "" || strings.EqualFold(name, "Authorization") || strings.EqualFold(name, "Content-Type") {
			continue // 内建头不可被覆盖
		}
		req.Header.Set(name, expandHeaderValue(h.Value, time.Now(), requestUUID()))
	}
	// 统一端点校验：公网 http 会把 API Key 明文发出去，必须在发请求前拒绝。
	if err := ValidateEndpoint(c.Endpoint); err != nil {
		return Explanation{}, false
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return Explanation{}, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Explanation{}, false
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if err != nil {
		return Explanation{}, false
	}
	var parsed Explanation
	if c.Provider == "openai-compatible" {
		var wrapper struct {
			Choices []struct {
				Message struct {
					Content string `json:"content"`
				} `json:"message"`
			} `json:"choices"`
		}
		if json.Unmarshal(raw, &wrapper) != nil || len(wrapper.Choices) == 0 {
			return Explanation{}, false
		}
		if json.Unmarshal([]byte(wrapper.Choices[0].Message.Content), &parsed) != nil {
			return Explanation{}, false
		}
	} else {
		var wrapper struct {
			Response string `json:"response"`
		}
		if json.Unmarshal(raw, &wrapper) != nil {
			return Explanation{}, false
		}
		if json.Unmarshal([]byte(wrapper.Response), &parsed) != nil {
			return Explanation{}, false
		}
	}
	parsed.What = capText(parsed.What)
	parsed.Purpose = capText(parsed.Purpose)
	parsed.Risk = capText(parsed.Risk)
	parsed.KeepImpact = capText(parsed.KeepImpact)
	// 「AI 只解释」硬闸门：输出含执行建议即整条丢弃，回退规则文案。
	if !FourPart.Validate(parsed) {
		return Explanation{}, false
	}
	parsed.Source = "ai"
	return parsed, true
}

func capText(s string) string {
	s = strings.TrimSpace(s)
	if len([]rune(s)) > 80 {
		s = string([]rune(s)[:80]) + "…"
	}
	return s
}
