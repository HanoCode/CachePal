// Package explain — startup-item analysis.
//
// Metadata-only, display-only AI output. Unlike the cleanup explainer, startup
// analysis MAY recommend keeping or disabling an item, but it MUST NOT emit
// commands, paths, or executable instructions. macOS does not expose per-item
// boot timing; boot impact is a qualitative judgement, never a measured value.
package explain

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"
)

// StartupItemMeta is the only data sent to the model for one startup item.
// No full path, no command line, no arguments, no file contents.
type StartupItemMeta struct {
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Source    string `json:"source"` // user | system
	AppSystem bool   `json:"appSystem"`
	CanToggle bool   `json:"canToggle"`
	RunAtLoad bool   `json:"runAtLoad"`
	Loaded    bool   `json:"loaded"`
	Disabled  bool   `json:"disabled"`
	Heavy     bool   `json:"heavy"` // heuristic: known resource-heavy daemon
}

// StartupExplanation is the five-part startup analysis shown in the UI.
type StartupExplanation struct {
	Function      string `json:"function"`
	EnableEffect  string `json:"enableEffect"`
	DisableEffect string `json:"disableEffect"`
	BootImpact    string `json:"bootImpact"`
	Advice        string `json:"advice"`
	Source        string `json:"source"` // rule | ai
}

// StartupOverviewContext is the aggregate input for the page-level analysis.
type StartupOverviewContext struct {
	Total       int    `json:"total"`
	Enabled     int    `json:"enabled"`
	UserLevel   int    `json:"userLevel"`
	SystemLevel int    `json:"systemLevel"`
	Toggleable  int    `json:"toggleable"`
	HeavyCount  int    `json:"heavyCount"`
	HeavyNames  string `json:"heavyNames,omitempty"`
}

// startupCommandPhrases are output patterns that turn a recommendation into an
// executable instruction. Any hit discards the whole AI response.
var startupCommandPhrases = []string{
	"sudo", "rm -", "kill ", "killall", "launchctl", "systemctl",
	"终端执行", "命令行", "运行命令", "执行以下", "打开终端",
	"删除文件", "卸载程序", "输入命令",
}

// ValidateStartupExplanation gates AI output: all five fields present, capped,
// and free of executable instructions. "建议禁用/保留" is allowed.
func ValidateStartupExplanation(e StartupExplanation) bool {
	fields := []string{e.Function, e.EnableEffect, e.DisableEffect, e.BootImpact, e.Advice}
	for _, text := range fields {
		text = strings.TrimSpace(text)
		if text == "" || len([]rune(text)) > 100 {
			return false
		}
		for _, phrase := range startupCommandPhrases {
			if strings.Contains(strings.ToLower(text), phrase) {
				return false
			}
		}
	}
	return true
}

// ValidateStartupOverview gates the page-level text: non-empty, capped, no
// executable instructions.
func ValidateStartupOverview(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" || len([]rune(s)) > 320 {
		return false
	}
	for _, phrase := range startupCommandPhrases {
		if strings.Contains(strings.ToLower(s), phrase) {
			return false
		}
	}
	return true
}

func startupItemPrompt(m StartupItemMeta) string {
	var b strings.Builder
	b.WriteString("你是 CachePal 的启动项解释助手。只依据下列元数据输出 JSON，字段：function（作用）、enableEffect（开启后的影响）、disableEffect（关闭后的影响）、bootImpact（对开机速度的定性判断）、advice（建议禁用或保留，并给一句理由）。\n")
	b.WriteString("每个字段不超过 60 个汉字。禁止输出命令、路径、参数或操作步骤；禁止编造精确耗时数字；不确定时明确写「无法从元数据判断」。\n")
	b.WriteString("macOS 不提供单个启动项的实测耗时，bootImpact 只能说「可能拖慢 / 影响较小 / 无法判断」，不得给出秒数。\n")
	b.WriteString("advice 只写「建议保留」或「建议禁用」加理由，不得要求用户执行任何命令。\n")
	b.WriteString("元数据：")
	b.WriteString(marshalStartupMeta(m))
	return b.String()
}

func startupOverviewPrompt(m StartupOverviewContext) string {
	var b strings.Builder
	b.WriteString("你是 CachePal 的启动项分析助手。只依据下列聚合数字输出一段中文（不超过 240 字）。\n")
	b.WriteString("说明：当前启动负担构成、哪些类型的启动项更可能拖慢登录、以及一条总体建议（建议保留现状 / 建议复核某类启动项）。\n")
	b.WriteString("禁止输出命令、路径、操作步骤或精确耗时数字；不得声称测到了实测耗时；不确定处明确说明。\n")
	b.WriteString("聚合数据：")
	b.WriteString(marshalStartupOverview(m))
	return b.String()
}

func marshalStartupMeta(m StartupItemMeta) string {
	b, _ := json.Marshal(m)
	return string(b)
}

func marshalStartupOverview(m StartupOverviewContext) string {
	b, _ := json.Marshal(m)
	return string(b)
}

// askStartupText sends one metadata-only prompt through the shared Client
// transport. It reuses the same endpoint validation, headers, key handling and
// provider switch as the other explain calls; ok=false means caller falls back.
func (c *Client) askStartupText(ctx context.Context, system, prompt string, jsonMode bool) (string, bool) {
	if c == nil || c.Model == "" {
		return "", false
	}
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = 12 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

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
		ollamaBody := map[string]any{
			"model": c.Model, "prompt": system + "\n" + prompt,
			"stream": false, "options": options,
		}
		if jsonMode {
			ollamaBody["format"] = "json"
		}
		payload, err = json.Marshal(ollamaBody)
	}
	if err != nil {
		return "", false
	}
	url := strings.TrimRight(c.Endpoint, "/")
	if c.Provider == "openai-compatible" {
		url += "/v1/chat/completions"
	} else {
		url += "/api/generate"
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
	// 与另外两个 explain 调用一致：公网 http 不得携带 API Key。
	if ValidateEndpoint(c.Endpoint) != nil {
		return "", false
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
		return strings.TrimSpace(wrapper.Choices[0].Message.Content), true
	}
	var wrapper struct {
		Response string `json:"response"`
	}
	if json.Unmarshal(raw, &wrapper) != nil {
		return "", false
	}
	return strings.TrimSpace(wrapper.Response), true
}

// StartupItem asks the model for a five-part, experience-based analysis of one
// startup item. On any failure ok=false and the caller uses the rule fallback.
func (c *Client) StartupItem(ctx context.Context, m StartupItemMeta) (StartupExplanation, bool) {
	raw, ok := c.askStartupText(ctx,
		"你是 CachePal 的启动项解释助手。只解释作用与影响，可建议保留或禁用，但绝不输出命令、路径或操作步骤。",
		startupItemPrompt(m), true)
	if !ok {
		return StartupExplanation{}, false
	}
	var e StartupExplanation
	if json.Unmarshal([]byte(raw), &e) != nil {
		return StartupExplanation{}, false
	}
	e.Function = capStartupText(e.Function)
	e.EnableEffect = capStartupText(e.EnableEffect)
	e.DisableEffect = capStartupText(e.DisableEffect)
	e.BootImpact = capStartupText(e.BootImpact)
	e.Advice = capStartupText(e.Advice)
	if !ValidateStartupExplanation(e) {
		return StartupExplanation{}, false
	}
	e.Source = "ai"
	return e, true
}

// StartupOverview asks for one aggregate, qualitative analysis of the list.
func (c *Client) StartupOverview(ctx context.Context, m StartupOverviewContext) (string, bool) {
	raw, ok := c.askStartupText(ctx,
		"你是 CachePal 的启动项分析助手。只依据聚合数字给出定性分析和一条建议，不输出命令、路径或精确耗时。",
		startupOverviewPrompt(m), false)
	if !ok || !ValidateStartupOverview(raw) {
		return "", false
	}
	return raw, true
}

func capStartupText(s string) string {
	s = strings.TrimSpace(s)
	if len([]rune(s)) > 240 {
		s = string([]rune(s)[:240]) + "…"
	}
	return s
}
