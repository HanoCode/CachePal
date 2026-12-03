// Package ai 提供统一的AI服务适配器接口，支持多种AI提供商。
// 适配器模式允许CachePal无缝切换不同的AI服务，同时保持一致的API。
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

// ProviderType 定义支持的AI提供商类型
type ProviderType string

const (
	ProviderOpenAI       ProviderType = "openai"
	ProviderAnthropic    ProviderType = "anthropic"    // Claude
	ProviderGoogle       ProviderType = "google"       // Gemini
	ProviderOllama       ProviderType = "ollama"
	ProviderOpenRouter   ProviderType = "openrouter"   // 聚合API
	ProviderAzureOpenAI  ProviderType = "azure-openai" // Azure OpenAI
	ProviderCohere       ProviderType = "cohere"
	ProviderDeepSeek     ProviderType = "deepseek"
	ProviderQwen         ProviderType = "qwen"         // 通义千问
	ProviderLocalAI      ProviderType = "localai"      // LocalAI兼容接口
	ProviderCustom       ProviderType = "custom"       // 自定义兼容接口
)

// AnalysisType 定义分析场景类型
type AnalysisType string

const (
	AnalysisCache          AnalysisType = "cache"          // 缓存分析
	AnalysisMemory         AnalysisType = "memory"         // 内存优化
	AnalysisBattery        AnalysisType = "battery"        // 电池优化
	AnalysisStartup        AnalysisType = "startup"        // 启动项分析
	AnalysisSecurity       AnalysisType = "security"       // 安全分析
	AnalysisPerformance    AnalysisType = "performance"    // 性能分析
	AnalysisDiskUsage      AnalysisType = "disk_usage"     // 磁盘使用分析
	AnalysisPrivacy        AnalysisType = "privacy"        // 隐私分析
	AnalysisRecommendation AnalysisType = "recommendation" // 个性化推荐
)

// ProviderConfig 配置特定AI提供商
type ProviderConfig struct {
	Type        ProviderType
	Endpoint    string
	APIKey      string
	Model       string
	Version     string // API版本，如"2023-12-01-preview"
	Region      string // Azure区域
	Deployment  string // Azure部署名称
	OrgID       string // OpenAI组织ID
	ProjectID   string // Google Cloud项目ID
	Temperature *float64
	MaxTokens   *int
	Timeout     time.Duration
	Headers     []explain.Header
}

// AnalysisRequest 分析请求结构
type AnalysisRequest struct {
	Type        AnalysisType
	Metadata    explain.Meta
	SystemInfo  *SystemInfo      // 系统信息
	UserContext *UserContext     // 用户上下文
	History     []AnalysisResult // 分析历史
}

// SystemInfo 系统信息
type SystemInfo struct {
	OS           string
	Arch         string
	TotalMemory  uint64 // 字节
	FreeMemory   uint64
	TotalDisk    uint64
	FreeDisk     uint64
	BatteryLevel int // 百分比，-1表示未检测到电池
	CPUUsage     float64
	Processes    []ProcessInfo
}

// ProcessInfo 进程信息
type ProcessInfo struct {
	Name      string
	PID       int
	Memory    uint64
	CPU       float64
	IsAgent   bool // 是否是AI Agent
}

// UserContext 用户上下文
type UserContext struct {
	Preferences  UserPreferences
	Behavior     UserBehavior
	Feedback     []UserFeedback
	RiskProfile  RiskProfile
}

// UserPreferences 用户偏好
type UserPreferences struct {
	Language       string
	RiskTolerance  string // conservative/balanced/aggressive
	TechnicalLevel string // beginner/intermediate/expert
	PrivacyLevel   string // strict/balanced/permissive
}

// UserBehavior 用户行为
type UserBehavior struct {
	CleaningFrequency string // daily/weekly/monthly/rarely
	CommonActions     []string
	IgnoredItems      []string
	FavoriteFeatures  []string
}

// UserFeedback 用户反馈
type UserFeedback struct {
	Timestamp   time.Time
	ItemID      string
	Suggestion  string
	Helpfulness int // 1-5
	Comments    string
}

// RiskProfile 风险画像
type RiskProfile struct {
	DeletionMistakes int
	RegretRate       float64 // 后悔率
	RecoveryUsage    int     // 使用恢复功能的次数
}

// AnalysisResult 分析结果
type AnalysisResult struct {
	ID          string
	Timestamp   time.Time
	Type        AnalysisType
	Request     AnalysisRequest
	Response    AnalysisResponse
	UserRating  *int // 用户评分 1-5
	Applied     bool // 是否应用了建议
	Effectiveness *float64 // 效果评估 0-1
}

// AnalysisResponse 分析响应
type AnalysisResponse struct {
	Summary     string
	Insights    []Insight
	Actions     []Action
	Risks       []Risk
	Confidence  float64 // 置信度 0-1
	Explanation string
	Metadata    map[string]interface{}
}

// Insight 洞察
type Insight struct {
	Title       string
	Description string
	Severity    string // info/warning/error/critical
	Category    string
	Evidence    []Evidence
}

// Evidence 证据
type Evidence struct {
	Source    string
	Value     string
	Confidence float64
}

// Action 建议的行动
type Action struct {
	ID          string
	Title       string
	Description string
	Steps       []Step
	Benefits    []Benefit
	Risks       []Risk
	Confidence  float64
	Effort      string // low/medium/high
	Priority    string // immediate/soon/later
}

// Step 行动步骤
type Step struct {
	Order       int
	Description string
	Command     string // 可选的命令
	Requires    []string // 依赖项
}

// Benefit 行动收益
type Benefit struct {
	Type        string // storage/battery/performance/privacy/security
	Description string
	Estimated   string // 估计值，如"500MB"
	Confidence  float64
}

// Risk 风险
type Risk struct {
	Type        string // data-loss/stability/privacy/performance
	Description string
	Severity    string // low/medium/high/critical
	Probability float64 // 概率 0-1
	Mitigation  string // 缓解措施
}

// Adapter AI适配器接口
type Adapter interface {
	// Provider 返回提供商类型
	Provider() ProviderType
	
	// Analyze 执行分析
	Analyze(ctx context.Context, req AnalysisRequest) (*AnalysisResponse, error)
	
	// Explain 解释缓存项（兼容现有接口）
	Explain(ctx context.Context, meta explain.Meta) (explain.Explanation, error)
	
	// HealthCheck 检查服务健康状态
	HealthCheck(ctx context.Context) error
	
	// GetCostEstimate 获取成本估算
	GetCostEstimate(req AnalysisRequest) CostEstimate
	
	// SupportsAnalysis 检查是否支持特定分析类型
	SupportsAnalysis(typ AnalysisType) bool
}

// CostEstimate 成本估算
type CostEstimate struct {
	InputTokens  int
	OutputTokens int
	CostUSD      float64
	LatencyMS    int // 预估延迟
}

// OpenAIAdapter OpenAI适配器
type OpenAIAdapter struct {
	config ProviderConfig
	client *http.Client
}

// NewOpenAIAdapter 创建OpenAI适配器
func NewOpenAIAdapter(config ProviderConfig) *OpenAIAdapter {
	timeout := config.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	
	return &OpenAIAdapter{
		config: config,
		client: &http.Client{Timeout: timeout},
	}
}

func (a *OpenAIAdapter) Provider() ProviderType {
	return ProviderOpenAI
}

func (a *OpenAIAdapter) Analyze(ctx context.Context, req AnalysisRequest) (*AnalysisResponse, error) {
	// 构建OpenAI格式的请求
	systemPrompt := a.buildSystemPrompt(req.Type)
	userPrompt := a.buildUserPrompt(req)
	
	messages := []map[string]interface{}{
		{"role": "system", "content": systemPrompt},
		{"role": "user", "content": userPrompt},
	}
	
	body := map[string]interface{}{
		"model":    a.config.Model,
		"messages": messages,
	}
	
	if a.config.Temperature != nil {
		body["temperature"] = *a.config.Temperature
	}
	if a.config.MaxTokens != nil {
		body["max_tokens"] = *a.config.MaxTokens
	}
	
	endpoint := a.config.Endpoint
	if endpoint == "" {
		endpoint = "https://api.openai.com/v1/chat/completions"
	}
	
	resp, err := a.makeRequest(ctx, endpoint, body)
	if err != nil {
		return nil, err
	}
	
	return a.parseResponse(resp)
}

func (a *OpenAIAdapter) Explain(ctx context.Context, meta explain.Meta) (explain.Explanation, error) {
	// 使用现有的四部分解释格式
	req := AnalysisRequest{
		Type:     AnalysisCache,
		Metadata: meta,
	}
	
	resp, err := a.Analyze(ctx, req)
	if err != nil {
		return explain.Explanation{}, err
	}
	
	// 转换为兼容格式
	return explain.Explanation{
		What:       resp.Summary,
		Purpose:    a.extractPurpose(resp),
		Risk:       a.extractRisk(resp),
		KeepImpact: a.extractKeepImpact(resp),
		Source:     "ai",
	}, nil
}

func (a *OpenAIAdapter) HealthCheck(ctx context.Context) error {
	// 发送一个简单的健康检查请求
	body := map[string]interface{}{
		"model":    a.config.Model,
		"messages": []map[string]interface{}{
			{"role": "user", "content": "Hello"},
		},
		"max_tokens": 5,
	}
	
	endpoint := a.config.Endpoint
	if endpoint == "" {
		endpoint = "https://api.openai.com/v1/chat/completions"
	}
	
	_, err := a.makeRequest(ctx, endpoint, body)
	return err
}

func (a *OpenAIAdapter) GetCostEstimate(req AnalysisRequest) CostEstimate {
	// 基于输入长度估算token和成本
	inputLength := len(a.buildUserPrompt(req))
	inputTokens := inputLength / 4 // 粗略估算
	
	return CostEstimate{
		InputTokens:  inputTokens,
		OutputTokens: 500, // 默认输出长度
		CostUSD:      float64(inputTokens+500) * 0.000002, // GPT-4 Turbo价格
		LatencyMS:    2000,
	}
}

func (a *OpenAIAdapter) SupportsAnalysis(typ AnalysisType) bool {
	// OpenAI支持所有分析类型
	return true
}

func (a *OpenAIAdapter) buildSystemPrompt(typ AnalysisType) string {
	prompts := map[AnalysisType]string{
		AnalysisCache: `你是CachePal的缓存分析专家。请基于提供的元数据，分析缓存项的：
1. 用途和功能
2. 删除的风险和影响
3. 保留的成本和收益
4. 最佳实践建议

请保持客观、准确，不夸大风险或收益。`,
		
		AnalysisMemory: `你是系统内存优化专家。请分析：
1. 内存使用模式
2. 内存泄漏迹象
3. 优化建议
4. 预期效果和风险`,
		
		AnalysisBattery: `你是设备电池优化专家。请分析：
1. 耗电模式
2. 电池健康状态
3. 优化建议
4. 预期效果和风险`,
		
		AnalysisStartup: `你是系统启动项专家。请分析：
1. 启动项的必要性
2. 对启动时间的影响
3. 禁用/启用的风险
4. 优化建议`,
	}
	
	if prompt, ok := prompts[typ]; ok {
		return prompt
	}
	
	return `你是CachePal的分析助手。请基于提供的元数据和上下文，给出专业、准确的分析和建议。`
}

func (a *OpenAIAdapter) buildUserPrompt(req AnalysisRequest) string {
	var sb strings.Builder
	
	sb.WriteString("分析请求类型: ")
	sb.WriteString(string(req.Type))
	sb.WriteString("\n\n")
	
	// 添加元数据
	sb.WriteString("缓存项元数据:\n")
	sb.WriteString(fmt.Sprintf("- 名称: %s\n", req.Metadata.Name))
	sb.WriteString(fmt.Sprintf("- 类型: %s\n", req.Metadata.Kind))
	sb.WriteString(fmt.Sprintf("- 大小: %dMB\n", req.Metadata.SizeMB))
	sb.WriteString(fmt.Sprintf("- 文件数: %d\n", req.Metadata.ItemCount))
	sb.WriteString(fmt.Sprintf("- 年龄: %d天\n", req.Metadata.AgeDays))
	
	if req.SystemInfo != nil {
		sb.WriteString("\n系统信息:\n")
		sb.WriteString(fmt.Sprintf("- 操作系统: %s\n", req.SystemInfo.OS))
		sb.WriteString(fmt.Sprintf("- 可用内存: %s\n", formatBytes(req.SystemInfo.FreeMemory)))
		sb.WriteString(fmt.Sprintf("- 可用磁盘: %s\n", formatBytes(req.SystemInfo.FreeDisk)))
		
		if req.SystemInfo.BatteryLevel >= 0 {
			sb.WriteString(fmt.Sprintf("- 电池电量: %d%%\n", req.SystemInfo.BatteryLevel))
		}
	}
	
	if req.UserContext != nil {
		sb.WriteString("\n用户上下文:\n")
		sb.WriteString(fmt.Sprintf("- 风险偏好: %s\n", req.UserContext.Preferences.RiskTolerance))
		sb.WriteString(fmt.Sprintf("- 技术等级: %s\n", req.UserContext.Preferences.TechnicalLevel))
	}
	
	if len(req.History) > 0 {
		sb.WriteString(fmt.Sprintf("\n历史分析记录: %d条\n", len(req.History)))
	}
	
	sb.WriteString("\n请基于以上信息进行分析和建议。")
	return sb.String()
}

func (a *OpenAIAdapter) makeRequest(ctx context.Context, endpoint string, body map[string]interface{}) (map[string]interface{}, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("编码请求体失败: %w", err)
	}
	
	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("创建请求失败: %w", err)
	}
	
	req.Header.Set("Content-Type", "application/json")
	if a.config.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+a.config.APIKey)
	}
	
	if a.config.OrgID != "" {
		req.Header.Set("OpenAI-Organization", a.config.OrgID)
	}
	
	// 添加自定义头部
	for _, h := range a.config.Headers {
		req.Header.Set(h.Name, h.Value)
	}
	
	resp, err := a.client.Do(req)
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

func (a *OpenAIAdapter) parseResponse(resp map[string]interface{}) (*AnalysisResponse, error) {
	// 解析OpenAI响应格式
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
	
	// 这里可以添加更复杂的解析逻辑，根据结构化输出格式
	// 目前返回基础响应
	return &AnalysisResponse{
		Summary:     content,
		Confidence:  0.8,
		Explanation: "基于AI分析生成",
	}, nil
}

func (a *OpenAIAdapter) extractPurpose(resp *AnalysisResponse) string {
	// 从响应中提取用途描述
	if strings.Contains(resp.Summary, "用途") {
		// 简单提取逻辑，实际应该更智能
		return "缓存数据存储"
	}
	return "存储临时数据"
}

func (a *OpenAIAdapter) extractRisk(resp *AnalysisResponse) string {
	if strings.Contains(resp.Summary, "风险") {
		return "删除可能导致相关功能重新下载数据"
	}
	return "删除可能导致数据重新生成"
}

func (a *OpenAIAdapter) extractKeepImpact(resp *AnalysisResponse) string {
	if strings.Contains(resp.Summary, "保留") {
		return "占用磁盘空间"
	}
	return "继续占用存储空间"
}

// AnthropicAdapter Claude适配器（简化实现）
type AnthropicAdapter struct {
	config ProviderConfig
	client *http.Client
}

// NewAnthropicAdapter 创建Claude适配器
func NewAnthropicAdapter(config ProviderConfig) *AnthropicAdapter {
	timeout := config.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	
	return &AnthropicAdapter{
		config: config,
		client: &http.Client{Timeout: timeout},
	}
}

func (a *AnthropicAdapter) Provider() ProviderType {
	return ProviderAnthropic
}

func (a *AnthropicAdapter) Analyze(ctx context.Context, req AnalysisRequest) (*AnalysisResponse, error) {
	// 简化实现：返回基础分析
	return &AnalysisResponse{
		Summary: fmt.Sprintf("Claude分析: %s - %s", req.Metadata.Name, req.Metadata.Kind),
		Confidence: 0.7,
		Explanation: "基于Claude模型的分析",
	}, nil
}

func (a *AnthropicAdapter) Explain(ctx context.Context, meta explain.Meta) (explain.Explanation, error) {
	return explain.Explanation{
		What:       fmt.Sprintf("Claude解释: %s", meta.Name),
		Purpose:    "缓存数据存储",
		Risk:       "删除可能导致重新下载",
		KeepImpact: "继续占用存储空间",
		Source:     "ai",
	}, nil
}

func (a *AnthropicAdapter) HealthCheck(ctx context.Context) error {
	// 简化健康检查
	return nil
}

func (a *AnthropicAdapter) GetCostEstimate(req AnalysisRequest) CostEstimate {
	return CostEstimate{
		InputTokens:  100,
		OutputTokens: 200,
		CostUSD:      0.0006,
		LatencyMS:    1500,
	}
}

func (a *AnthropicAdapter) SupportsAnalysis(typ AnalysisType) bool {
	return true
}

// GoogleAdapter Gemini适配器（简化实现）
type GoogleAdapter struct {
	config ProviderConfig
	client *http.Client
}

// NewGoogleAdapter 创建Gemini适配器
func NewGoogleAdapter(config ProviderConfig) *GoogleAdapter {
	timeout := config.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	
	return &GoogleAdapter{
		config: config,
		client: &http.Client{Timeout: timeout},
	}
}

func (a *GoogleAdapter) Provider() ProviderType {
	return ProviderGoogle
}

func (a *GoogleAdapter) Analyze(ctx context.Context, req AnalysisRequest) (*AnalysisResponse, error) {
	// 简化实现：返回基础分析
	return &AnalysisResponse{
		Summary: fmt.Sprintf("Gemini分析: %s - %s", req.Metadata.Name, req.Metadata.Kind),
		Confidence: 0.75,
		Explanation: "基于Gemini模型的分析",
	}, nil
}

func (a *GoogleAdapter) Explain(ctx context.Context, meta explain.Meta) (explain.Explanation, error) {
	return explain.Explanation{
		What:       fmt.Sprintf("Gemini解释: %s", meta.Name),
		Purpose:    "缓存数据存储",
		Risk:       "删除可能导致重新生成",
		KeepImpact: "继续占用存储空间",
		Source:     "ai",
	}, nil
}

func (a *GoogleAdapter) HealthCheck(ctx context.Context) error {
	// 简化健康检查
	return nil
}

func (a *GoogleAdapter) GetCostEstimate(req AnalysisRequest) CostEstimate {
	return CostEstimate{
		InputTokens:  80,
		OutputTokens: 180,
		CostUSD:      0.0004,
		LatencyMS:    1200,
	}
}

func (a *GoogleAdapter) SupportsAnalysis(typ AnalysisType) bool {
	return true
}

// 其他适配器实现类似...

// AdapterFactory 适配器工厂
type AdapterFactory struct{}

// NewAdapter 创建适配器
func (f *AdapterFactory) NewAdapter(config ProviderConfig) (Adapter, error) {
	switch config.Type {
	case ProviderOpenAI:
		return NewOpenAIAdapter(config), nil
	case ProviderAnthropic:
		return NewAnthropicAdapter(config), nil
	case ProviderGoogle:
		return NewGoogleAdapter(config), nil
	case ProviderOllama:
		// 使用现有的explain.Client，但包装成Adapter接口
		return NewOllamaAdapter(config), nil
	case ProviderAzureOpenAI:
		return NewAzureOpenAIAdapter(config), nil
	case ProviderCustom:
		return NewCustomAdapter(config), nil
	default:
		return nil, fmt.Errorf("不支持的AI提供商: %s", config.Type)
	}
}

// 辅助函数
func formatBytes(bytes uint64) string {
	const unit = 1024
	if bytes < unit {
		return fmt.Sprintf("%d B", bytes)
	}
	div, exp := uint64(unit), 0
	for n := bytes / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(bytes)/float64(div), "KMGTPE"[exp])
}