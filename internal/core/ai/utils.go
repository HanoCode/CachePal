package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/HanoCode/CachePal/internal/core/explain"
)

// makeHTTPRequest 通用的HTTP请求函数
func makeHTTPRequest(ctx context.Context, client *http.Client, endpoint string, 
	body map[string]interface{}, baseHeaders map[string]string, 
	customHeaders []explain.Header) (map[string]interface{}, error) {
	
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("编码请求体失败: %w", err)
	}
	
	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("创建请求失败: %w", err)
	}
	
	req.Header.Set("Content-Type", "application/json")
	
	// 添加基础头部
	for key, value := range baseHeaders {
		req.Header.Set(key, value)
	}
	
	// 添加自定义头部
	for _, h := range customHeaders {
		req.Header.Set(h.Name, h.Value)
	}
	
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("请求失败: %w", err)
	}
	defer resp.Body.Close()
	
	if resp.StatusCode != http.StatusOK {
		bodyBytes, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("API返回错误: %d %s", resp.StatusCode, string(bodyBytes))
	}
	
	var result map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("解析响应失败: %w", err)
	}
	
	return result, nil
}

// parseOpenAIResponse 解析OpenAI兼容的响应格式
func parseOpenAIResponse(resp map[string]interface{}) (*AnalysisResponse, error) {
	choices, ok := resp["choices"].([]interface{})
	if !ok || len(choices) == 0 {
		return nil, fmt.Errorf("无效的响应格式: 缺少choices")
	}
	
	firstChoice, ok := choices[0].(map[string]interface{})
	if !ok {
		return nil, fmt.Errorf("无效的响应格式: choice不是对象")
	}
	
	message, ok := firstChoice["message"].(map[string]interface{})
	if !ok {
		return nil, fmt.Errorf("无效的响应格式: 缺少message")
	}
	
	content, ok := message["content"].(string)
	if !ok {
		return nil, fmt.Errorf("无效的响应格式: 缺少content")
	}
	
	// 尝试解析结构化输出
	var analysisResp AnalysisResponse
	if err := json.Unmarshal([]byte(content), &analysisResp); err == nil {
		// 成功解析为结构化JSON
		return &analysisResp, nil
	}
	
	// 如果是纯文本，转换为基础响应
	return &AnalysisResponse{
		Summary:     content,
		Confidence:  0.8,
		Explanation: "基于AI分析生成",
		Metadata: map[string]interface{}{
			"response_format": "text",
			"parsed":          false,
		},
	}, nil
}

// parseClaudeResponse 解析Claude响应
func parseClaudeResponse(resp map[string]interface{}) (*AnalysisResponse, error) {
	content, ok := resp["content"].([]interface{})
	if !ok || len(content) == 0 {
		return nil, fmt.Errorf("无效的Claude响应格式")
	}
	
	firstContent, ok := content[0].(map[string]interface{})
	if !ok {
		return nil, fmt.Errorf("无效的Claude内容格式")
	}
	
	text, ok := firstContent["text"].(string)
	if !ok {
		return nil, fmt.Errorf("Claude响应缺少文本内容")
	}
	
	// Claude通常返回结构化文本
	lines := strings.Split(text, "\n")
	if len(lines) > 0 && strings.Contains(lines[0], "{") {
		// 可能是JSON格式
		var analysisResp AnalysisResponse
		if err := json.Unmarshal([]byte(text), &analysisResp); err == nil {
			return &analysisResp, nil
		}
	}
	
	return &AnalysisResponse{
		Summary:     text,
		Confidence:  0.85,
		Explanation: "基于Claude模型分析",
		Metadata: map[string]interface{}{
			"model":       "claude",
			"structured":  false,
		},
	}, nil
}

// CustomAdapter 自定义适配器
type CustomAdapter struct {
	config ProviderConfig
	client *http.Client
}

// NewCustomAdapter 创建自定义适配器
func NewCustomAdapter(config ProviderConfig) *CustomAdapter {
	timeout := config.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	
	return &CustomAdapter{
		config: config,
		client: &http.Client{Timeout: timeout},
	}
}

func (c *CustomAdapter) Provider() ProviderType {
	return ProviderCustom
}

func (c *CustomAdapter) Analyze(ctx context.Context, req AnalysisRequest) (*AnalysisResponse, error) {
	// 自定义端点，支持多种格式
	endpoint := c.config.Endpoint
	if endpoint == "" {
		return nil, fmt.Errorf("自定义适配器需要配置端点")
	}
	
	// 根据端点推断API格式
	var body map[string]interface{}
	if strings.Contains(endpoint, "openai") || strings.Contains(endpoint, "chat/completions") {
		body = c.buildOpenAIFormat(req)
	} else if strings.Contains(endpoint, "anthropic") || strings.Contains(endpoint, "messages") {
		body = c.buildClaudeFormat(req)
	} else {
		// 默认使用OpenAI格式
		body = c.buildOpenAIFormat(req)
	}
	
	resp, err := makeHTTPRequest(ctx, c.client, endpoint, body, 
		map[string]string{"Authorization": "Bearer " + c.config.APIKey}, c.config.Headers)
	if err != nil {
		return nil, err
	}
	
	// 尝试多种解析方式
	if analysis, err := parseOpenAIResponse(resp); err == nil {
		return analysis, nil
	}
	if analysis, err := parseClaudeResponse(resp); err == nil {
		return analysis, nil
	}
	
	// 通用解析
	return &AnalysisResponse{
		Summary:     "自定义AI服务响应",
		Confidence:  0.7,
		Explanation: "来自自定义端点的分析",
		Metadata:    resp,
	}, nil
}

func (c *CustomAdapter) buildOpenAIFormat(req AnalysisRequest) map[string]interface{} {
	return map[string]interface{}{
		"model": c.config.Model,
		"messages": []map[string]interface{}{
			{"role": "system", "content": "分析缓存和系统优化"},
			{"role": "user", "content": c.buildUserPrompt(req)},
		},
		"temperature": 0.7,
		"max_tokens":  1000,
	}
}

func (c *CustomAdapter) buildClaudeFormat(req AnalysisRequest) map[string]interface{} {
	return map[string]interface{}{
		"model": c.config.Model,
		"messages": []map[string]interface{}{
			{"role": "user", "content": c.buildUserPrompt(req)},
		},
		"max_tokens": 1000,
	}
}

func (c *CustomAdapter) buildUserPrompt(req AnalysisRequest) string {
	return fmt.Sprintf("请分析以下缓存项：%s，类型：%s，大小：%dMB", 
		req.Metadata.Name, req.Metadata.Kind, req.Metadata.SizeMB)
}

func (c *CustomAdapter) Explain(ctx context.Context, meta explain.Meta) (explain.Explanation, error) {
	req := AnalysisRequest{
		Type:     AnalysisCache,
		Metadata: meta,
	}
	
	resp, err := c.Analyze(ctx, req)
	if err != nil {
		return explain.Explanation{}, err
	}
	
	return explain.Explanation{
		What:       resp.Summary,
		Purpose:    "自定义AI分析",
		Risk:       "基于AI评估的风险",
		KeepImpact: "基于AI评估的影响",
		Source:     "ai",
	}, nil
}

func (c *CustomAdapter) HealthCheck(ctx context.Context) error {
	// 发送简单请求检查端点
	testBody := map[string]interface{}{
		"model": c.config.Model,
		"messages": []map[string]interface{}{
			{"role": "user", "content": "test"},
		},
		"max_tokens": 1,
	}
	
	_, err := makeHTTPRequest(ctx, c.client, c.config.Endpoint, testBody,
		map[string]string{"Authorization": "Bearer " + c.config.APIKey}, c.config.Headers)
	
	return err
}

func (c *CustomAdapter) GetCostEstimate(req AnalysisRequest) CostEstimate {
	// 自定义端点成本未知
	return CostEstimate{
		InputTokens:  100,
		OutputTokens: 200,
		CostUSD:      0.0, // 未知
		LatencyMS:    2000,
	}
}

func (c *CustomAdapter) SupportsAnalysis(typ AnalysisType) bool {
	// 自定义端点理论上支持所有类型
	return true
}