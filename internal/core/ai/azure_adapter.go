package ai

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/HanoCode/CachePal/internal/core/explain"
)

// AzureOpenAIAdapter Azure OpenAI适配器
type AzureOpenAIAdapter struct {
	config ProviderConfig
	client *http.Client
}

// NewAzureOpenAIAdapter 创建Azure OpenAI适配器
func NewAzureOpenAIAdapter(config ProviderConfig) *AzureOpenAIAdapter {
	timeout := config.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	
	return &AzureOpenAIAdapter{
		config: config,
		client: &http.Client{Timeout: timeout},
	}
}

func (a *AzureOpenAIAdapter) Provider() ProviderType {
	return ProviderAzureOpenAI
}

func (a *AzureOpenAIAdapter) Analyze(ctx context.Context, req AnalysisRequest) (*AnalysisResponse, error) {
	// 构建Azure OpenAI专用端点
	endpoint := a.buildAzureEndpoint()
	
	systemPrompt := a.buildSystemPrompt(req.Type)
	userPrompt := a.buildUserPrompt(req)
	
	messages := []map[string]interface{}{
		{"role": "system", "content": systemPrompt},
		{"role": "user", "content": userPrompt},
	}
	
	body := map[string]interface{}{
		"messages": messages,
	}
	
	if a.config.Temperature != nil {
		body["temperature"] = *a.config.Temperature
	}
	if a.config.MaxTokens != nil {
		body["max_tokens"] = *a.config.MaxTokens
	}
	
	// Azure OpenAI需要API版本
	if a.config.Version == "" {
		a.config.Version = "2023-12-01-preview"
	}
	
	// 添加API版本到查询参数
	fullEndpoint := fmt.Sprintf("%s?api-version=%s", endpoint, a.config.Version)
	
	resp, err := a.makeAzureRequest(ctx, fullEndpoint, body)
	if err != nil {
		return nil, err
	}
	
	return a.parseAzureResponse(resp)
}

func (a *AzureOpenAIAdapter) Explain(ctx context.Context, meta explain.Meta) (explain.Explanation, error) {
	req := AnalysisRequest{
		Type:     AnalysisCache,
		Metadata: meta,
	}
	
	resp, err := a.Analyze(ctx, req)
	if err != nil {
		return explain.Explanation{}, err
	}
	
	return explain.Explanation{
		What:       resp.Summary,
		Purpose:    a.extractPurpose(resp),
		Risk:       a.extractRisk(resp),
		KeepImpact: a.extractKeepImpact(resp),
		Source:     "ai",
	}, nil
}

func (a *AzureOpenAIAdapter) HealthCheck(ctx context.Context) error {
	endpoint := a.buildAzureEndpoint()
	fullEndpoint := fmt.Sprintf("%s?api-version=%s", endpoint, a.config.Version)
	
	body := map[string]interface{}{
		"messages": []map[string]interface{}{
			{"role": "user", "content": "Hello"},
		},
		"max_tokens": 5,
	}
	
	_, err := a.makeAzureRequest(ctx, fullEndpoint, body)
	return err
}

func (a *AzureOpenAIAdapter) GetCostEstimate(req AnalysisRequest) CostEstimate {
	inputLength := len(a.buildUserPrompt(req))
	inputTokens := inputLength / 4
	
	// Azure OpenAI成本估算
	costPerToken := 0.0000015 // GPT-35-Turbo价格
	
	return CostEstimate{
		InputTokens:  inputTokens,
		OutputTokens: 500,
		CostUSD:      float64(inputTokens+500) * costPerToken,
		LatencyMS:    1500,
	}
}

func (a *AzureOpenAIAdapter) SupportsAnalysis(typ AnalysisType) bool {
	// Azure OpenAI支持所有分析类型
	return true
}

func (a *AzureOpenAIAdapter) buildAzureEndpoint() string {
	if a.config.Endpoint != "" {
		return a.config.Endpoint
	}
	
	// 构建标准Azure OpenAI端点
	// 格式: https://{resource}.openai.azure.com/openai/deployments/{deployment}/chat/completions
	if a.config.Region == "" {
		a.config.Region = "eastus"
	}
	if a.config.Deployment == "" {
		a.config.Deployment = "gpt-35-turbo"
	}
	
	return fmt.Sprintf("https://%s.openai.azure.com/openai/deployments/%s/chat/completions",
		a.config.Region, a.config.Deployment)
}

func (a *AzureOpenAIAdapter) buildSystemPrompt(typ AnalysisType) string {
	basePrompt := `你是Azure OpenAI驱动的CachePal分析助手。请基于提供的系统元数据和用户上下文，给出精准、实用的分析。

要求：
1. 保持客观中立，不夸大风险或收益
2. 提供可操作的具体建议
3. 考虑企业级部署的安全性要求
4. 优先考虑合规性和数据保护`

	switch typ {
	case AnalysisSecurity:
		return basePrompt + "\n\n重点分析安全风险、合规要求和数据保护措施。"
	case AnalysisPrivacy:
		return basePrompt + "\n\n重点分析隐私风险、数据匿名化建议和合规要求。"
	case AnalysisPerformance:
		return basePrompt + "\n\n重点分析性能瓶颈、优化建议和资源利用率。"
	default:
		return basePrompt
	}
}

func (a *AzureOpenAIAdapter) buildUserPrompt(req AnalysisRequest) string {
	var sb strings.Builder
	
	sb.WriteString("分析类型: ")
	sb.WriteString(string(req.Type))
	sb.WriteString("\n\n")
	
	// 企业级分析需要更多上下文
	sb.WriteString("=== 分析目标 ===\n")
	sb.WriteString("为企业环境提供专业级分析和建议\n\n")
	
	sb.WriteString("=== 元数据 ===\n")
	sb.WriteString(fmt.Sprintf("名称: %s\n", req.Metadata.Name))
	sb.WriteString(fmt.Sprintf("类型: %s\n", req.Metadata.Kind))
	sb.WriteString(fmt.Sprintf("大小: %dMB\n", req.Metadata.SizeMB))
	sb.WriteString(fmt.Sprintf("文件数: %d\n", req.Metadata.ItemCount))
	sb.WriteString(fmt.Sprintf("年龄: %d天\n", req.Metadata.AgeDays))
	
	if req.SystemInfo != nil {
		sb.WriteString("\n=== 系统状态 ===\n")
		sb.WriteString(fmt.Sprintf("操作系统: %s\n", req.SystemInfo.OS))
		sb.WriteString(fmt.Sprintf("总内存: %s\n", formatBytes(req.SystemInfo.TotalMemory)))
		sb.WriteString(fmt.Sprintf("可用内存: %s (%.1f%%)\n", 
			formatBytes(req.SystemInfo.FreeMemory),
			float64(req.SystemInfo.FreeMemory)/float64(req.SystemInfo.TotalMemory)*100))
		sb.WriteString(fmt.Sprintf("总磁盘: %s\n", formatBytes(req.SystemInfo.TotalDisk)))
		sb.WriteString(fmt.Sprintf("可用磁盘: %s (%.1f%%)\n",
			formatBytes(req.SystemInfo.FreeDisk),
			float64(req.SystemInfo.FreeDisk)/float64(req.SystemInfo.TotalDisk)*100))
		sb.WriteString(fmt.Sprintf("CPU使用率: %.1f%%\n", req.SystemInfo.CPUUsage))
		
		// 列出AI相关的进程
		var aiProcesses []string
		for _, p := range req.SystemInfo.Processes {
			if p.IsAgent {
				aiProcesses = append(aiProcesses, p.Name)
			}
		}
		if len(aiProcesses) > 0 {
			sb.WriteString(fmt.Sprintf("AI相关进程: %s\n", strings.Join(aiProcesses, ", ")))
		}
	}
	
	if req.UserContext != nil {
		sb.WriteString("\n=== 用户配置 ===\n")
		sb.WriteString(fmt.Sprintf("风险偏好: %s\n", req.UserContext.Preferences.RiskTolerance))
		sb.WriteString(fmt.Sprintf("技术等级: %s\n", req.UserContext.Preferences.TechnicalLevel))
		sb.WriteString(fmt.Sprintf("隐私等级: %s\n", req.UserContext.Preferences.PrivacyLevel))
		sb.WriteString(fmt.Sprintf("语言: %s\n", req.UserContext.Preferences.Language))
		
		if len(req.UserContext.Behavior.CommonActions) > 0 {
			sb.WriteString(fmt.Sprintf("常用操作: %s\n", 
				strings.Join(req.UserContext.Behavior.CommonActions, ", ")))
		}
	}
	
	sb.WriteString("\n=== 分析要求 ===\n")
	switch req.Type {
	case AnalysisSecurity:
		sb.WriteString("请重点分析:\n")
		sb.WriteString("1. 安全风险和漏洞\n")
		sb.WriteString("2. 合规性检查\n")
		sb.WriteString("3. 数据保护建议\n")
		sb.WriteString("4. 访问控制建议\n")
	case AnalysisPerformance:
		sb.WriteString("请重点分析:\n")
		sb.WriteString("1. 性能瓶颈\n")
		sb.WriteString("2. 资源优化机会\n")
		sb.WriteString("3. 扩展性建议\n")
		sb.WriteString("4. 成本效益分析\n")
	case AnalysisPrivacy:
		sb.WriteString("请重点分析:\n")
		sb.WriteString("1. 隐私风险\n")
		sb.WriteString("2. 数据匿名化需求\n")
		sb.WriteString("3. GDPR/CCPA合规性\n")
		sb.WriteString("4. 数据保留策略\n")
	}
	
	sb.WriteString("\n请提供专业、详细的分析报告。")
	return sb.String()
}

func (a *AzureOpenAIAdapter) makeAzureRequest(ctx context.Context, endpoint string, body map[string]interface{}) (map[string]interface{}, error) {
	return a.makeGenericRequest(ctx, endpoint, body, map[string]string{
		"api-key": a.config.APIKey,
	})
}

func (a *AzureOpenAIAdapter) makeGenericRequest(ctx context.Context, endpoint string, body map[string]interface{}, headers map[string]string) (map[string]interface{}, error) {
	// 使用与OpenAIAdapter类似的请求逻辑
	// 这里简化为调用外部函数
	return makeHTTPRequest(ctx, a.client, endpoint, body, headers, a.config.Headers)
}

func (a *AzureOpenAIAdapter) parseAzureResponse(resp map[string]interface{}) (*AnalysisResponse, error) {
	// Azure OpenAI响应格式与OpenAI兼容
	return parseOpenAIResponse(resp)
}

func (a *AzureOpenAIAdapter) extractPurpose(resp *AnalysisResponse) string {
	if len(resp.Insights) > 0 {
		return resp.Insights[0].Description
	}
	return "企业级数据存储"
}

func (a *AzureOpenAIAdapter) extractRisk(resp *AnalysisResponse) string {
	if len(resp.Risks) > 0 {
		return resp.Risks[0].Description
	}
	return "删除可能影响企业合规性"
}

func (a *AzureOpenAIAdapter) extractKeepImpact(resp *AnalysisResponse) string {
	if len(resp.Actions) > 0 && len(resp.Actions[0].Benefits) > 0 {
		return resp.Actions[0].Benefits[0].Description
	}
	return "继续占用企业存储资源"
}