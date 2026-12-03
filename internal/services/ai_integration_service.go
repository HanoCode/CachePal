package services

import (
	"context"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/HanoCode/CachePal/internal/core/ai"
	"github.com/HanoCode/CachePal/internal/core/explain"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// AIIntegrationService AI集成服务
type AIIntegrationService struct {
	app *application.App

	// 核心组件
	adapters               *AdapterManager
	analysisService        *AIAnalysisService
	cacheService           *AICacheService
	performanceService     *AIPerformanceService
	personalizationService *PersonalizationService

	// 状态
	mu            sync.RWMutex
	initialized   bool
	healthStatus  *HealthStatus
	usageStats    *UsageStatistics
	eventHandlers []AIEventHandler
}

// AdapterManager 适配器管理器
type AdapterManager struct {
	mu       sync.RWMutex
	adapters map[ai.ProviderType]ai.Adapter
	factory  *ai.AdapterFactory
}

// HealthStatus 健康状态
type HealthStatus struct {
	mu        sync.RWMutex
	status    map[string]string // provider -> status
	lastCheck time.Time
	overall   string // healthy/degraded/unhealthy
	issues    []HealthIssue
}

// HealthIssue 健康问题
type HealthIssue struct {
	Provider   string
	Issue      string
	Severity   string
	Timestamp  time.Time
	Resolution string
}

// UsageStatistics 使用统计
type UsageStatistics struct {
	mu               sync.RWMutex
	totalAnalyses    int64
	successful       int64
	failed           int64
	totalTokens      int64
	totalCostUSD     float64
	avgLatency       time.Duration
	userSatisfaction float64
	topFeatures      []string
	peakHours        []int
}

// AIEventHandler AI事件处理器
type AIEventHandler interface {
	HandleEvent(event *AIEvent) error
}

// AIEvent AI事件
type AIEvent struct {
	Type      string
	Timestamp time.Time
	Data      map[string]interface{}
	Severity  string // info/warning/error
}

// NewAIIntegrationService 创建AI集成服务
func NewAIIntegrationService(app *application.App) *AIIntegrationService {
	service := &AIIntegrationService{
		app: app,
		adapters: &AdapterManager{
			adapters: make(map[ai.ProviderType]ai.Adapter),
			factory:  &ai.AdapterFactory{},
		},
		healthStatus: &HealthStatus{
			status:  make(map[string]string),
			overall: "unknown",
		},
		usageStats:    &UsageStatistics{},
		eventHandlers: make([]AIEventHandler, 0),
	}

	return service
}

// Initialize 初始化服务
func (s *AIIntegrationService) Initialize(settings *Settings) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.initialized {
		return nil
	}

	log.Println("正在初始化AI集成服务...")

	// 1. 初始化适配器
	if err := s.initializeAdapters(settings); err != nil {
		return fmt.Errorf("初始化适配器失败: %w", err)
	}

	// 2. 初始化分析服务
	s.analysisService = NewAIAnalysisService(s.app)

	// 3. 初始化缓存服务
	s.cacheService = NewAICacheService()

	// 4. 初始化性能服务
	s.performanceService = NewAIPerformanceService()

	// 5. 初始化个性化服务
	s.personalizationService = NewPersonalizationService()

	// 6. 注册适配器到性能服务
	s.registerAdaptersToPerformanceService()

	// 7. 启动健康检查
	go s.startHealthMonitoring()

	// 8. 启动使用统计收集
	go s.collectUsageStatistics()

	s.initialized = true
	s.healthStatus.overall = "healthy"
	s.healthStatus.lastCheck = time.Now()

	log.Println("AI集成服务初始化完成")
	s.emitEvent("initialized", map[string]interface{}{
		"timestamp": time.Now(),
		"adapters":  len(s.adapters.adapters),
	})

	return nil
}

// initializeAdapters 初始化适配器
func (s *AIIntegrationService) initializeAdapters(settings *Settings) error {
	// 基于设置初始化适配器

	// 1. Ollama适配器（如果启用）
	if settings.AIExplain && (settings.AIProvider == "ollama" || settings.AIProvider == "") {
		config := ai.ProviderConfig{
			Type:     ai.ProviderOllama,
			Endpoint: settings.AIEndpoint,
			Model:    settings.AIModel,
			APIKey:   settings.AIAPIKey,
			Timeout:  time.Duration(settings.AITimeoutMs) * time.Millisecond,
		}

		adapter, err := s.adapters.factory.NewAdapter(config)
		if err != nil {
			log.Printf("创建Ollama适配器失败: %v", err)
		} else {
			s.adapters.RegisterAdapter(adapter)
		}
	}

	// 2. OpenAI适配器
	if settings.AIExplain && settings.AIProvider == "openai-compatible" {
		config := ai.ProviderConfig{
			Type:     ai.ProviderOpenAI,
			Endpoint: "https://api.openai.com/v1",
			Model:    "gpt-4-turbo-preview",
			APIKey:   settings.AIAPIKey,
			Timeout:  30 * time.Second,
		}

		adapter, err := s.adapters.factory.NewAdapter(config)
		if err != nil {
			log.Printf("创建OpenAI适配器失败: %v", err)
		} else {
			s.adapters.RegisterAdapter(adapter)
		}
	}

	// 3. 根据设置添加更多适配器
	// ...

	return nil
}

// registerAdaptersToPerformanceService 注册适配器到性能服务
func (s *AIIntegrationService) registerAdaptersToPerformanceService() {
	s.adapters.mu.RLock()
	defer s.adapters.mu.RUnlock()

	for _, adapter := range s.adapters.adapters {
		s.performanceService.RegisterAdapter(adapter)
	}
}

// Analyze 执行分析
func (s *AIIntegrationService) Analyze(ctx context.Context, reqDTO AnalysisRequestDTO) (*AnalysisResponseDTO, error) {
	if !s.initialized {
		return nil, fmt.Errorf("AI集成服务未初始化")
	}

	// 1. 检查服务健康状态
	if !s.isHealthy() {
		return nil, fmt.Errorf("AI服务当前不可用")
	}

	// 2. 获取个性化配置
	personalizedReq, err := s.personalizationService.GetPersonalizedAnalysis("default", reqDTO.Type)
	if err != nil {
		log.Printf("获取个性化配置失败: %v", err)
		// 继续使用默认配置
	}

	// 3. 构建AI请求
	aiReq, err := s.analysisService.buildAIRequest(reqDTO)
	if err != nil {
		return nil, fmt.Errorf("构建AI请求失败: %w", err)
	}

	// 合并个性化配置
	if personalizedReq != nil {
		aiReq.UserContext = personalizedReq.UserContext
	}

	// 4. 检查缓存
	cacheKey := s.analysisService.generateCacheKey(reqDTO)
	if cached, ok := s.cacheService.Get("analysis_cache", cacheKey); ok {
		s.usageStats.recordCacheHit()
		s.emitEvent("cache_hit", map[string]interface{}{
			"request_type": reqDTO.Type,
			"cache_key":    cacheKey,
		})
		return s.analysisService.convertToDTO(cached), nil
	}

	// 5. 执行分析（带性能优化）
	start := time.Now()
	resp, err := s.performanceService.AnalyzeWithOptimization(ctx, aiReq)
	latency := time.Since(start)

	// 6. 处理结果
	if err != nil {
		s.usageStats.recordFailure()
		s.emitEvent("analysis_failed", map[string]interface{}{
			"request_type": reqDTO.Type,
			"error":        err.Error(),
			"latency":      latency.String(),
		})
		return nil, fmt.Errorf("分析失败: %w", err)
	}

	// 7. 创建分析结果
	result := &ai.AnalysisResult{
		ID:        cacheKey,
		Timestamp: time.Now(),
		Type:      ai.AnalysisType(reqDTO.Type),
		Request:   *aiReq,
		Response:  *resp,
	}

	// 8. 缓存结果
	s.cacheService.Set("analysis_cache", cacheKey, result)

	// 9. 记录使用统计
	s.usageStats.recordSuccess(latency)

	// 10. 更新个性化学习
	go s.personalizationService.RecordAnalysis("default", reqDTO.Type, latency, true, result)

	// 11. 触发事件
	s.emitEvent("analysis_completed", map[string]interface{}{
		"request_type": reqDTO.Type,
		"latency":      latency.String(),
		"confidence":   resp.Confidence,
		"provider":     "ai", // 实际应从响应获取
	})

	// 12. 转换为DTO返回
	return s.analysisService.convertToDTO(result), nil
}

// Explain 解释缓存项（兼容现有接口）
func (s *AIIntegrationService) Explain(ctx context.Context, meta explain.Meta) (explain.Explanation, error) {
	if !s.initialized {
		return explain.Explanation{}, fmt.Errorf("AI集成服务未初始化")
	}

	// 使用适配器进行解释
	s.adapters.mu.RLock()
	defer s.adapters.mu.RUnlock()

	// 尝试使用第一个可用的适配器
	for _, adapter := range s.adapters.adapters {
		if adapter.SupportsAnalysis(ai.AnalysisCache) {
			explanation, err := adapter.Explain(ctx, meta)
			if err == nil {
				s.usageStats.recordExplanation()
				return explanation, nil
			}
			log.Printf("适配器解释失败: %v", err)
		}
	}

	// 所有适配器都失败，返回规则回退
	return explain.Explanation{}, fmt.Errorf("所有AI适配器都失败")
}

// GetHealthStatus 获取健康状态
func (s *AIIntegrationService) GetHealthStatus() map[string]interface{} {
	s.healthStatus.mu.RLock()
	defer s.healthStatus.mu.RUnlock()

	status := map[string]interface{}{
		"overall":     s.healthStatus.overall,
		"last_check":  s.healthStatus.lastCheck.Format(time.RFC3339),
		"issue_count": len(s.healthStatus.issues),
		"providers":   s.healthStatus.status,
	}

	// 添加未解决的问题
	var unresolvedIssues []map[string]interface{}
	for _, issue := range s.healthStatus.issues {
		unresolvedIssues = append(unresolvedIssues, map[string]interface{}{
			"provider":   issue.Provider,
			"issue":      issue.Issue,
			"severity":   issue.Severity,
			"timestamp":  issue.Timestamp.Format(time.RFC3339),
			"resolution": issue.Resolution,
		})
	}
	status["issues"] = unresolvedIssues

	return status
}

// GetUsageStatistics 获取使用统计
func (s *AIIntegrationService) GetUsageStatistics() map[string]interface{} {
	s.usageStats.mu.RLock()
	defer s.usageStats.mu.RUnlock()

	return map[string]interface{}{
		"total_analyses":    s.usageStats.totalAnalyses,
		"successful":        s.usageStats.successful,
		"failed":            s.usageStats.failed,
		"success_rate":      fmt.Sprintf("%.1f%%", float64(s.usageStats.successful)/float64(s.usageStats.totalAnalyses+1)*100),
		"total_tokens":      s.usageStats.totalTokens,
		"total_cost_usd":    fmt.Sprintf("%.4f", s.usageStats.totalCostUSD),
		"avg_latency_ms":    fmt.Sprintf("%.0f", float64(s.usageStats.avgLatency)/float64(time.Millisecond)),
		"user_satisfaction": fmt.Sprintf("%.1f%%", s.usageStats.userSatisfaction*100),
		"top_features":      s.usageStats.topFeatures,
		"peak_hours":        s.usageStats.peakHours,
	}
}

// GetPerformanceMetrics 获取性能指标
func (s *AIIntegrationService) GetPerformanceMetrics() map[string]interface{} {
	if s.performanceService == nil {
		return map[string]interface{}{"error": "性能服务未初始化"}
	}

	return s.performanceService.GetPerformanceMetrics()
}

// GetCacheStatistics 获取缓存统计
func (s *AIIntegrationService) GetCacheStatistics() map[string]interface{} {
	if s.cacheService == nil {
		return map[string]interface{}{"error": "缓存服务未初始化"}
	}

	return s.cacheService.GetStats()
}

// SubmitFeedback 提交用户反馈
func (s *AIIntegrationService) SubmitFeedback(feedback FeedbackDTO) error {
	if s.personalizationService == nil {
		return fmt.Errorf("个性化服务未初始化")
	}

	// 创建反馈记录
	fbRecord := &FeedbackRecord{
		AnalysisID:  feedback.AnalysisID,
		ActionID:    feedback.ActionID,
		Helpfulness: feedback.Helpfulness,
		Comments:    feedback.Comments,
		Applied:     feedback.Applied,
		Outcome:     s.determineOutcome(feedback),
	}

	// 记录反馈
	if err := s.personalizationService.RecordFeedback("default", fbRecord); err != nil {
		return fmt.Errorf("记录反馈失败: %w", err)
	}

	// 更新用户满意度
	s.usageStats.updateSatisfaction(feedback.Helpfulness)

	// 触发事件
	s.emitEvent("feedback_submitted", map[string]interface{}{
		"analysis_id": feedback.AnalysisID,
		"helpfulness": feedback.Helpfulness,
		"applied":     feedback.Applied,
	})

	return nil
}

// GetPersonalizedRecommendations 获取个性化推荐
func (s *AIIntegrationService) GetPersonalizedRecommendations() ([]PersonalizedRecommendation, error) {
	if s.personalizationService == nil {
		return nil, fmt.Errorf("个性化服务未初始化")
	}

	return s.personalizationService.GenerateRecommendations("default")
}

// ClearCache 清除缓存
func (s *AIIntegrationService) ClearCache(cacheType string) int {
	if s.cacheService == nil {
		return 0
	}

	return s.cacheService.ClearCache(cacheType)
}

// ResetStatistics 重置统计
func (s *AIIntegrationService) ResetStatistics() {
	if s.performanceService != nil {
		s.performanceService.ResetMetrics()
	}

	s.usageStats.reset()

	s.emitEvent("statistics_reset", map[string]interface{}{
		"timestamp": time.Now(),
	})
}

// RegisterEventHandler 注册事件处理器
func (s *AIIntegrationService) RegisterEventHandler(handler AIEventHandler) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.eventHandlers = append(s.eventHandlers, handler)
}

// startHealthMonitoring 启动健康监控
func (s *AIIntegrationService) startHealthMonitoring() {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()

	for range ticker.C {
		s.checkHealth()
	}
}

// checkHealth 检查健康状态
func (s *AIIntegrationService) checkHealth() {
	s.healthStatus.mu.Lock()
	defer s.healthStatus.mu.Unlock()

	s.healthStatus.lastCheck = time.Now()

	// 检查所有适配器
	healthyCount := 0
	totalCount := 0

	s.adapters.mu.RLock()
	for provider, adapter := range s.adapters.adapters {
		totalCount++
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		err := adapter.HealthCheck(ctx)
		cancel()

		if err == nil {
			s.healthStatus.status[string(provider)] = "healthy"
			healthyCount++
		} else {
			s.healthStatus.status[string(provider)] = fmt.Sprintf("unhealthy: %v", err)

			// 记录健康问题
			issue := HealthIssue{
				Provider:   string(provider),
				Issue:      err.Error(),
				Severity:   "warning",
				Timestamp:  time.Now(),
				Resolution: "检查网络连接和API配置",
			}
			s.healthStatus.issues = append(s.healthStatus.issues, issue)

			// 触发事件
			s.emitEvent("provider_unhealthy", map[string]interface{}{
				"provider": provider,
				"error":    err.Error(),
			})
		}
	}
	s.adapters.mu.RUnlock()

	// 更新总体状态
	if totalCount == 0 {
		s.healthStatus.overall = "uninitialized"
	} else if healthyCount == totalCount {
		s.healthStatus.overall = "healthy"
	} else if healthyCount > 0 {
		s.healthStatus.overall = "degraded"
	} else {
		s.healthStatus.overall = "unhealthy"
	}

	// 清理过期的健康问题（保留最近24小时）
	s.cleanupOldHealthIssues()
}

// cleanupOldHealthIssues 清理旧的健康问题
func (s *AIIntegrationService) cleanupOldHealthIssues() {
	var recentIssues []HealthIssue
	cutoff := time.Now().Add(-24 * time.Hour)

	for _, issue := range s.healthStatus.issues {
		if issue.Timestamp.After(cutoff) {
			recentIssues = append(recentIssues, issue)
		}
	}

	s.healthStatus.issues = recentIssues
}

// collectUsageStatistics 收集使用统计
func (s *AIIntegrationService) collectUsageStatistics() {
	ticker := time.NewTicker(1 * time.Hour)
	defer ticker.Stop()

	for range ticker.C {
		s.updateUsagePatterns()
	}
}

// updateUsagePatterns 更新使用模式
func (s *AIIntegrationService) updateUsagePatterns() {
	// 分析使用模式，如高峰时段、常用功能等
	// 这里简化实现
	currentHour := time.Now().Hour()

	s.usageStats.mu.Lock()

	// 更新高峰时段检测
	found := false
	for _, hour := range s.usageStats.peakHours {
		if hour == currentHour {
			found = true
			break
		}
	}
	if !found {
		s.usageStats.peakHours = append(s.usageStats.peakHours, currentHour)
	}

	s.usageStats.mu.Unlock()
}

// isHealthy 检查服务是否健康
func (s *AIIntegrationService) isHealthy() bool {
	s.healthStatus.mu.RLock()
	defer s.healthStatus.mu.RUnlock()

	return s.healthStatus.overall == "healthy" || s.healthStatus.overall == "degraded"
}

// determineOutcome 确定反馈结果
func (s *AIIntegrationService) determineOutcome(feedback FeedbackDTO) string {
	if feedback.Helpfulness >= 4 {
		return "positive"
	} else if feedback.Helpfulness <= 2 {
		return "negative"
	}
	return "neutral"
}

// emitEvent 触发事件
func (s *AIIntegrationService) emitEvent(eventType string, data map[string]interface{}) {
	event := &AIEvent{
		Type:      eventType,
		Timestamp: time.Now(),
		Data:      data,
		Severity:  "info",
	}

	// 发送到Wails事件系统
	if s.app != nil {
		_ = s.app.Event.Emit("ai:event:"+eventType, data)
	}

	// 调用注册的事件处理器
	for _, handler := range s.eventHandlers {
		go func(h AIEventHandler) {
			if err := h.HandleEvent(event); err != nil {
				log.Printf("事件处理器失败: %v", err)
			}
		}(handler)
	}
}

// AdapterManager 方法

// RegisterAdapter 注册适配器
func (am *AdapterManager) RegisterAdapter(adapter ai.Adapter) {
	am.mu.Lock()
	defer am.mu.Unlock()

	am.adapters[adapter.Provider()] = adapter
	log.Printf("已注册适配器: %s", adapter.Provider())
}

// GetAdapter 获取适配器
func (am *AdapterManager) GetAdapter(provider ai.ProviderType) (ai.Adapter, bool) {
	am.mu.RLock()
	defer am.mu.RUnlock()

	adapter, exists := am.adapters[provider]
	return adapter, exists
}

// ListAdapters 列出所有适配器
func (am *AdapterManager) ListAdapters() []ai.ProviderType {
	am.mu.RLock()
	defer am.mu.RUnlock()

	var providers []ai.ProviderType
	for provider := range am.adapters {
		providers = append(providers, provider)
	}

	return providers
}

// UsageStatistics 方法

// recordSuccess 记录成功分析
func (us *UsageStatistics) recordSuccess(latency time.Duration) {
	us.mu.Lock()
	defer us.mu.Unlock()

	us.totalAnalyses++
	us.successful++

	// 更新平均延迟
	if us.totalAnalyses == 1 {
		us.avgLatency = latency
	} else {
		totalLatency := us.avgLatency*time.Duration(us.totalAnalyses-1) + latency
		us.avgLatency = totalLatency / time.Duration(us.totalAnalyses)
	}
}

// recordFailure 记录失败分析
func (us *UsageStatistics) recordFailure() {
	us.mu.Lock()
	defer us.mu.Unlock()

	us.totalAnalyses++
	us.failed++
}

// recordCacheHit 记录缓存命中
func (us *UsageStatistics) recordCacheHit() {
	us.mu.Lock()
	defer us.mu.Unlock()

	us.totalAnalyses++
	us.successful++ // 缓存命中视为成功
}

// recordExplanation 记录解释
func (us *UsageStatistics) recordExplanation() {
	us.mu.Lock()
	defer us.mu.Unlock()

	us.totalAnalyses++
	us.successful++
}

// updateSatisfaction 更新用户满意度
func (us *UsageStatistics) updateSatisfaction(helpfulness int) {
	us.mu.Lock()
	defer us.mu.Unlock()

	// 简单更新满意度
	if helpfulness > 0 {
		score := float64(helpfulness) / 5.0
		if us.userSatisfaction == 0 {
			us.userSatisfaction = score
		} else {
			us.userSatisfaction = (us.userSatisfaction*0.9 + score*0.1)
		}
	}
}

// reset 重置统计
func (us *UsageStatistics) reset() {
	us.mu.Lock()
	defer us.mu.Unlock()

	us.totalAnalyses = 0
	us.successful = 0
	us.failed = 0
	us.totalTokens = 0
	us.totalCostUSD = 0
	us.avgLatency = 0
	us.userSatisfaction = 0
	us.topFeatures = []string{}
	us.peakHours = []int{}
}

// 辅助函数
func contains(slice []string, item string) bool {
	for _, s := range slice {
		if s == item {
			return true
		}
	}
	return false
}
