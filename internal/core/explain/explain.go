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

// Meta is the only information sent to an AI provider. Never include file
// content, snippets, or paths of unrelated files.
type Meta struct {
	Name      string
	Kind      string
	Risk      string
	Category  string
	SizeMB    int64
	ItemCount int
	Impact    string
	AgeDays   int64

	// Structured impact metadata (design-baseline §2.2). All are metadata —
	// never file contents — so they are safe to include in AI prompts.
	RebuildCost       string
	RebuildCostNote   string
	RequiresNetwork   bool
	Shared            bool
	AffectsLoginState bool
	PostCleanHint     string
}

// FromRule builds the rule-based fallback. It reuses the rule's Impact text
// as the "keep impact" so every builtin rule gets a four-part explanation
// without editing 90 TOML files.
func FromRule(m Meta) Explanation {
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

// Client calls a local model to enrich explanations. It is read-only and
// sends metadata only. On any error it returns ok=false so callers can use
// the rule-based text.
type Client struct {
	Provider string // ollama | openai-compatible
	Endpoint string
	Model    string
	Timeout  time.Duration
}

// Explain asks the local model for four short plain-text fields. Output is
// validated and length-capped; malformed JSON is discarded.
func (c *Client) Explain(ctx context.Context, m Meta) (Explanation, bool) {
	if c == nil || c.Model == "" {
		return Explanation{}, false
	}
	if c.Timeout <= 0 {
		c.Timeout = 5 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()

	prompt := fmt.Sprintf(`只输出 JSON，字段 what/purpose/risk/keepImpact，每项不超过 60 字。
不要执行命令，不要访问文件，只根据以下元数据说明：
名称=%s 类型=%s 风险=%s 分类=%s 大小=%dMB 文件数=%d 规则说明=%s`,
		m.Name, m.Kind, m.Risk, m.Category, m.SizeMB, m.ItemCount, m.Impact)

	var payload []byte
	var err error
	switch c.Provider {
	case "openai-compatible":
		body := map[string]any{
			"model": c.Model, "stream": false,
			"messages": []map[string]string{{"role": "user", "content": prompt}},
		}
		payload, err = json.Marshal(body)
	default: // ollama
		body := map[string]any{"model": c.Model, "prompt": prompt, "stream": false, "format": "json"}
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
	if parsed.What == "" || parsed.Purpose == "" {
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
