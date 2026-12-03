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

// SummaryContext 是发给模型的「扫描级摘要」唯一输入。
// 与 AiExplainContext 一样是 metadata-only：只有聚合数字、类别与来源名，
// 绝不含文件路径、文件内容或可执行载荷。
type SummaryContext struct {
	DiskTotalMB int64           `json:"diskTotalMB"`
	DiskFreeMB  int64           `json:"diskFreeMB"`
	ReclaimMB   int64           `json:"reclaimMB"`
	SourceCount int             `json:"sourceCount"`
	Coverage    string          `json:"coverage,omitempty"`
	TopSources  []SummarySource `json:"topSources"`
	GrowthTop   string          `json:"growthTop,omitempty"`
	GrowthMB    int64           `json:"growthMB,omitempty"`
}

// SummarySource 是摘要里的一条来源元数据。
type SummarySource struct {
	Name     string `json:"name"`
	Category string `json:"category"`
	SizeMB   int64  `json:"sizeMB"`
	Risk     string `json:"risk"`
}

// SummaryPrompt 生成「解释型摘要」提示词。硬约束：只描述事实与变化，
// 不给清理建议、不给结论、不输出命令。输出闸门见 ValidateSummary。
func SummaryPrompt(m SummaryContext) string {
	var b strings.Builder
	b.WriteString("你只输出一段中文自然语言摘要（不超过 160 字），只描述事实与变化，禁止任何清理建议、删除指令、命令或结论。\n")
	b.WriteString("禁止出现：建议清理、建议删除、可以删除、应该清理、无需保留、尽快清理、应立即删除。\n")
	fmt.Fprintf(&b, "磁盘总量=%dMB 当前可用=%dMB 可清理上限=%dMB 扫描来源数=%d\n",
		m.DiskTotalMB, m.DiskFreeMB, m.ReclaimMB, m.SourceCount)
	if m.Coverage != "" {
		fmt.Fprintf(&b, "归因覆盖率=%s\n", m.Coverage)
	}
	for _, s := range m.TopSources {
		fmt.Fprintf(&b, "来源=%s 类别=%s 大小=%dMB 风险=%s\n", s.Name, s.Category, s.SizeMB, s.Risk)
	}
	if m.GrowthTop != "" && m.GrowthMB > 0 {
		fmt.Fprintf(&b, "近期增长最大来源=%s（+%dMB）\n", m.GrowthTop, m.GrowthMB)
	}
	b.WriteString("只基于上述数字说明：空间现状、主要由什么构成、近期发生了什么变化；不确定处明确说明，不得编造。")
	return b.String()
}

// ValidateSummary 检查摘要是否仍是纯解释：非空、长度受限、不含执行建议措辞。
func ValidateSummary(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" || len([]rune(s)) > 240 {
		return false
	}
	for _, phrase := range executionAdvicePhrases {
		if strings.Contains(s, phrase) {
			return false
		}
	}
	return true
}

// Summary asks the model for a display-only health summary.
// 复用 Client 的 provider/endpoint/header 配置；失败返回 ok=false，由调用方降级为不展示。
func (c *Client) Summary(ctx context.Context, m SummaryContext) (string, bool) {
	if c == nil || c.Model == "" {
		return "", false
	}
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = 12 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	prompt := SummaryPrompt(m)
	system := "你是 CachePal 的磁盘状况解释助手。只描述事实和变化，不给清理建议、不输出命令、不下结论。"

	var payload []byte
	var err error
	if c.Provider == "openai-compatible" {
		body := map[string]any{
			"model": c.Model, "stream": false,
			"messages": []map[string]string{
				{"role": "system", "content": system},
				{"role": "user", "content": prompt},
			},
		}
		if c.Temperature != nil {
			body["temperature"] = *c.Temperature
		}
		if c.MaxTokens != nil {
			body["max_tokens"] = *c.MaxTokens
		}
		if c.reasoningDisabled() {
			body["thinking"] = map[string]string{"type": "disabled"}
			body["enable_thinking"] = false
		}
		payload, err = json.Marshal(body)
	} else {
		options := map[string]any{}
		if c.Temperature != nil {
			options["temperature"] = *c.Temperature
		}
		if c.MaxTokens != nil {
			options["num_predict"] = *c.MaxTokens
		}
		payload, err = json.Marshal(map[string]any{
			"model": c.Model, "prompt": system + "\n" + prompt,
			"stream": false, "options": options,
		})
	}
	if err != nil {
		return "", false
	}

	url := strings.TrimRight(c.Endpoint, "/")
	if c.Provider != "openai-compatible" {
		url += "/api/generate"
	} else {
		url += "/v1/chat/completions"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return "", false
	}
	req.Header.Set("Content-Type", "application/json")
	if strings.TrimSpace(c.APIKey) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(c.APIKey))
	}
	for _, h := range c.Headers {
		name := strings.TrimSpace(h.Name)
		if name == "" || strings.EqualFold(name, "Authorization") || strings.EqualFold(name, "Content-Type") {
			continue
		}
		req.Header.Set(name, expandHeaderValue(h.Value, time.Now(), requestUUID()))
	}
	// 统一端点校验：公网 http 会把 API Key 明文发出去，必须在发请求前拒绝。
	if err := ValidateEndpoint(c.Endpoint); err != nil {
		return string(""), false
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", false
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 32*1024))
	if err != nil {
		return "", false
	}
	var text string
	if c.Provider == "openai-compatible" {
		var wrapper struct {
			Choices []struct {
				Message struct {
					Content string `json:"content"`
				} `json:"message"`
			} `json:"choices"`
		}
		if json.Unmarshal(raw, &wrapper) != nil || len(wrapper.Choices) == 0 {
			return "", false
		}
		text = strings.TrimSpace(wrapper.Choices[0].Message.Content)
	} else {
		var wrapper struct {
			Response string `json:"response"`
		}
		if json.Unmarshal(raw, &wrapper) != nil {
			return "", false
		}
		text = strings.TrimSpace(wrapper.Response)
	}
	if !ValidateSummary(text) {
		return "", false
	}
	return text, true
}
