// Streaming AI explanation, mirroring mangodisk's transport semantics:
// OpenAI-compatible providers stream SSE with
// stream:true + stream_options.include_usage, deltas split into a text channel
// and a reasoning channel (delta.reasoning_content / delta.reasoning), and the
// usage block arrives in the final SSE frame. Ollama streams NDJSON over
// /api/generate. The accumulated text is only parsed into the four-part
// Explanation after the stream completes, so validation and the "explain
// only" gate stay identical to the non-streaming path.
package explain

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Delta is one streaming chunk. Reasoning never becomes final-answer text.
type Delta struct {
	Kind string `json:"kind"` // "text" | "reasoning"
	Text string `json:"text"`
}

// Usage is the token accounting returned by the provider (nil when absent).
type Usage struct {
	PromptTokens     *int64 `json:"promptTokens"`
	CompletionTokens *int64 `json:"completionTokens"`
}

const (
	maxStreamWireBytes = 4 << 20 // 与 mangodisk 相同的线制上限
	maxReasoningBytes  = 256 << 20
	maxTextBytes       = 64 << 10
)

func requestUUID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "0"
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return hex.EncodeToString(b[:4]) + "-" + hex.EncodeToString(b[4:6]) + "-" +
		hex.EncodeToString(b[6:8]) + "-" + hex.EncodeToString(b[8:10]) + "-" + hex.EncodeToString(b[10:])
}

type streamState struct {
	text      strings.Builder
	reasoning strings.Builder
	usage     Usage
	done      bool
	finish    string
}

// feedSSE parses one chunk of OpenAI-compatible SSE data into deltas.
func (s *streamState) feedSSE(chunk []byte, emit func(Delta)) error {
	if len(s.text.String())+len(s.reasoning.String()) > maxStreamWireBytes {
		return errors.New("output_limit")
	}
	for _, rawLine := range bytes.Split(chunk, []byte("\n")) {
		line := strings.TrimSpace(string(rawLine))
		if line == "" {
			continue
		}
		if strings.HasSuffix(line, "data: [DONE]") || line == "data: [DONE]" {
			s.done = true
			continue
		}
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" || data == "[DONE]" {
			if data == "[DONE]" {
				s.done = true
			}
			continue
		}
		var frame struct {
			Choices []struct {
				Delta struct {
					Content          string  `json:"content"`
					ReasoningContent *string `json:"reasoning_content"`
					Reasoning        *string `json:"reasoning"`
				} `json:"delta"`
				FinishReason *string `json:"finish_reason"`
			} `json:"choices"`
			Usage *struct {
				PromptTokens     *int64 `json:"prompt_tokens"`
				CompletionTokens *int64 `json:"completion_tokens"`
			} `json:"usage"`
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal([]byte(data), &frame) != nil {
			continue // 心跳或无法解析的分片直接跳过
		}
		if frame.Error != nil {
			return errors.New("provider_error")
		}
		for _, ch := range frame.Choices {
			if ch.FinishReason != nil {
				s.finish = *ch.FinishReason
				s.done = true
			}
			// 加密 reasoning_details 不会被解码；reasoning_content 与 reasoning
			// 同时出现时只取第一个，避免重复渲染。
			if ch.Delta.ReasoningContent != nil {
				if s.reasoning.Len() <= maxReasoningBytes {
					s.reasoning.WriteString(*ch.Delta.ReasoningContent)
					emit(Delta{Kind: "reasoning", Text: *ch.Delta.ReasoningContent})
				}
			} else if ch.Delta.Reasoning != nil {
				if s.reasoning.Len() <= maxReasoningBytes {
					s.reasoning.WriteString(*ch.Delta.Reasoning)
					emit(Delta{Kind: "reasoning", Text: *ch.Delta.Reasoning})
				}
			}
			if ch.Delta.Content != "" {
				if s.text.Len() > maxTextBytes {
					return errors.New("output_limit")
				}
				s.text.WriteString(ch.Delta.Content)
				emit(Delta{Kind: "text", Text: ch.Delta.Content})
			}
		}
		if frame.Usage != nil {
			s.usage.PromptTokens = frame.Usage.PromptTokens
			s.usage.CompletionTokens = frame.Usage.CompletionTokens
		}
	}
	return nil
}

// feedNDJSON parses Ollama's line-delimited /api/generate stream.
func (s *streamState) feedNDJSON(chunk []byte, emit func(Delta)) error {
	for _, rawLine := range bytes.Split(chunk, []byte("\n")) {
		line := strings.TrimSpace(string(rawLine))
		if line == "" {
			continue
		}
		var frame struct {
			Response   string `json:"response"`
			Done       bool   `json:"done"`
			PromptEval *int64 `json:"prompt_eval_count"`
			Eval       *int64 `json:"eval_count"`
			Error      string `json:"error"`
		}
		if json.Unmarshal([]byte(line), &frame) != nil {
			continue
		}
		if frame.Error != "" {
			return errors.New("provider_error")
		}
		if frame.PromptEval != nil {
			s.usage.PromptTokens = frame.PromptEval
		}
		if frame.Eval != nil {
			s.usage.CompletionTokens = frame.Eval
		}
		if frame.Response != "" {
			if s.text.Len() > maxTextBytes {
				return errors.New("output_limit")
			}
			s.text.WriteString(frame.Response)
			emit(Delta{Kind: "text", Text: frame.Response})
		}
		if frame.Done {
			s.done = true
		}
	}
	return nil
}

// ExplainStream streams the four-part explanation for one item. Deltas are
// forwarded through onDelta as they arrive; the completed (validated)
// Explanation is returned only after the stream ends. Cancellation is owned by
// the caller's ctx. The result carries a Status usable by the UI.
func (c *Client) ExplainStream(ctx context.Context, m Meta, onDelta func(Delta)) (Explanation, Usage, Result) {
	if c == nil || c.Model == "" {
		return Explanation{}, Usage{}, Result{Status: StatusNotConfigured, Err: "未配置模型"}
	}
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	prompt := FourPart.Prompt(m)
	var payload []byte
	var url string
	var err error
	switch c.Provider {
	case "openai-compatible":
		body := map[string]any{
			"model":          c.Model,
			"stream":         true,
			"stream_options": map[string]bool{"include_usage": true},
			"messages": []map[string]string{
				{"role": "system", "content": "你是 CachePal 的缓存解释助手。只解释事实、风险和保留影响，不给清理建议，不输出可执行命令。"},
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
		url = strings.TrimRight(c.Endpoint, "/") + "/v1/chat/completions"
	default: // ollama
		options := map[string]any{}
		if c.Temperature != nil {
			options["temperature"] = *c.Temperature
		}
		if c.MaxTokens != nil {
			options["num_predict"] = *c.MaxTokens
		}
		payload, err = json.Marshal(map[string]any{
			"model":   c.Model,
			"prompt":  prompt,
			"stream":  true,
			"format":  "json",
			"options": options,
		})
		url = strings.TrimRight(c.Endpoint, "/") + "/api/generate"
	}
	if err != nil {
		return Explanation{}, Usage{}, Result{Status: StatusUnknown, Err: "请求构建失败"}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return Explanation{}, Usage{}, Result{Status: StatusUnknown, Err: "请求构建失败"}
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
		return Explanation{}, Usage{}, Result{Status: StatusConnection, Err: "AI 端点不安全：" + err.Error()}
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return Explanation{}, Usage{}, Result{Status: StatusCancelled, Err: "已取消"}
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return Explanation{}, Usage{}, Result{Status: StatusTimeout, Err: "请求超时"}
		}
		return Explanation{}, Usage{}, Result{Status: StatusConnection, Err: "无法连接 AI 服务"}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Explanation{}, Usage{}, Result{Status: StatusQuota, Err: fmt.Sprintf("服务返回 %d", resp.StatusCode)}
	}

	state := &streamState{}
	reader := bufio.NewReaderSize(resp.Body, 64*1024)
	feed := state.feedSSE
	if c.Provider != "openai-compatible" {
		feed = state.feedNDJSON
	}
	buf := make([]byte, 0, 64*1024)
	for {
		if ctx.Err() != nil {
			return Explanation{}, Usage{}, Result{Status: StatusCancelled, Err: "已取消"}
		}
		n, rerr := reader.Read(buf[:cap(buf)])
		if n > 0 {
			if ferr := feed(buf[:n], onDelta); ferr != nil {
				if ferr.Error() == "output_limit" {
					return Explanation{}, Usage{}, Result{Status: StatusInvalidResponse, Err: "响应超出长度上限"}
				}
				return Explanation{}, Usage{}, Result{Status: StatusInvalidResponse, Err: "服务返回错误"}
			}
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				break
			}
			if ctx.Err() != nil {
				return Explanation{}, Usage{}, Result{Status: StatusCancelled, Err: "已取消"}
			}
			return Explanation{}, Usage{}, Result{Status: StatusConnection, Err: "连接中断"}
		}
	}
	if !state.done {
		return Explanation{}, Usage{}, Result{Status: StatusEmptyResponse, Err: "流式响应未正常结束"}
	}
	if state.finish == "length" {
		return Explanation{}, state.usage, Result{Status: StatusInvalidResponse, Err: "响应超出长度上限"}
	}
	text := strings.TrimSpace(state.text.String())
	if text == "" {
		return Explanation{}, state.usage, Result{Status: StatusEmptyResponse, Err: "AI 未返回内容"}
	}
	var parsed Explanation
	if json.Unmarshal([]byte(text), &parsed) != nil {
		return Explanation{}, state.usage, Result{Status: StatusInvalidResponse, Err: "AI 输出格式无效"}
	}
	parsed.What = capText(parsed.What)
	parsed.Purpose = capText(parsed.Purpose)
	parsed.Risk = capText(parsed.Risk)
	parsed.KeepImpact = capText(parsed.KeepImpact)
	if !FourPart.Validate(parsed) {
		return Explanation{}, state.usage, Result{Status: StatusInvalidResponse, Err: "AI 输出未通过校验"}
	}
	parsed.Source = "ai"
	return parsed, state.usage, Result{Status: StatusOK}
}
