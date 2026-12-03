package ai

import (
	"context"
	"fmt"

	"github.com/HanoCode/CachePal/internal/core/explain"
)

// OllamaAdapter Ollama适配器
type OllamaAdapter struct {
	config ProviderConfig
	client *explain.Client
}

// NewOllamaAdapter 创建Ollama适配器
func NewOllamaAdapter(config ProviderConfig) *OllamaAdapter {
	// 将ProviderConfig转换为explain.Client
	headers := make([]explain.Header, 0, len(config.Headers))
	for _, h := range config.Headers {
		headers = append(headers, explain.Header{
			Name:  h.Name,
			Value: h.Value,
		})
	}
	
	client := &explain.Client{
		Provider:    "ollama",
		Endpoint:    config.Endpoint,
		Model:       config.Model,
		APIKey:      config.APIKey,
		Temperature: config.Temperature,
		MaxTokens:   config.MaxTokens,
		Timeout:     config.Timeout,
		Headers:     headers,
	}
	
	return &OllamaAdapter{
		config: config,
		client: client,
	}
}

func (a *OllamaAdapter) Provider() ProviderType {
	return ProviderOllama
}

func (a *OllamaAdapter) Analyze(ctx context.Context, req AnalysisRequest) (*AnalysisResponse, error) {
	// Ollama主要支持缓存分析
	if req.Type != AnalysisCache {
		return a.fallbackAnalysis(req)
	}
	
	// 使用现有的Explain功能
	explanation, ok := a.client.Explain(ctx, req.Metadata)
	if !ok {
		return nil, fmt.Errorf("Ollama解释失败")
	}
	
	// 转换为AnalysisResponse
	return &AnalysisResponse{
		Summary: fmt.Sprintf("%s - %s", explanation.What, explanation.Purpose),
		Insights: []Insight{
			{
				Title:       "缓存分析",
				Description: explanation.What,
				Severity:    "info",
				Category:    "cache",
			},
		},
		Actions: []Action{
			{
				ID:          "analyze_cache",
				Title:       "分析完成",
				Description: "已分析缓存项的用途和风险",
				Confidence:  0.9,
				Effort:      "low",
				Priority:    "immediate",
			},
		},
		Risks: []Risk{
			{
				Type:        "data-loss",
				Description: explanation.Risk,
				Severity:    "low",
				Probability: 0.1,
				Mitigation:  "建议先移动到回收站",
			},
		},
		Confidence:  0.8,
		Explanation: "基于本地Ollama模型分析",
		Metadata: map[string]interface{}{
			"source": "ollama",
			"model":  a.config.Model,
		},
	}, nil
}

func (a *OllamaAdapter) Explain(ctx context.Context, meta explain.Meta) (explain.Explanation, error) {
	explanation, ok := a.client.Explain(ctx, meta)
	if !ok {
		return explain.Explanation{}, fmt.Errorf("解释失败")
	}
	return explanation, nil
}

func (a *OllamaAdapter) HealthCheck(ctx context.Context) error {
	// 发送一个简单的测试请求
	testMeta := explain.Meta{
		Name:      "test",
		Kind:      "cache",
		SizeMB:    1,
		ItemCount: 1,
		AgeDays:   7,
	}
	
	_, ok := a.client.Explain(ctx, testMeta)
	if !ok {
		return fmt.Errorf("Ollama健康检查失败")
	}
	
	return nil
}

func (a *OllamaAdapter) GetCostEstimate(req AnalysisRequest) CostEstimate {
	// Ollama本地运行，成本为零
	return CostEstimate{
		InputTokens:  100,
		OutputTokens: 200,
		CostUSD:      0.0,
		LatencyMS:    1000,
	}
}

func (a *OllamaAdapter) SupportsAnalysis(typ AnalysisType) bool {
	// Ollama主要支持缓存分析
	return typ == AnalysisCache
}

func (a *OllamaAdapter) fallbackAnalysis(req AnalysisRequest) (*AnalysisResponse, error) {
	// 对于不支持的分析类型，返回基础分析
	return &AnalysisResponse{
		Summary: "Ollama主要支持缓存分析，对于" + string(req.Type) + "建议使用其他AI服务",
		Insights: []Insight{
			{
				Title:       "分析类型限制",
				Description: "当前配置的Ollama模型主要针对缓存分析优化",
				Severity:    "info",
				Category:    "limitation",
			},
		},
		Actions: []Action{
			{
				ID:          "switch_provider",
				Title:       "切换AI服务",
				Description: "考虑使用OpenAI或Claude进行更全面的分析",
				Steps: []Step{
					{Order: 1, Description: "在设置中配置OpenAI或Claude API"},
					{Order: 2, Description: "选择相应的分析类型"},
				},
				Confidence: 0.9,
				Effort:     "medium",
				Priority:   "soon",
			},
		},
		Confidence:  0.7,
		Explanation: "Ollama模型能力限制",
	}, nil
}