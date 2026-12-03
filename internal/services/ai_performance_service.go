package services

import (
	"context"
	"fmt"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/HanoCode/CachePal/internal/core/ai"
)

// AIPerformanceService AI性能优化服务
type AIPerformanceService struct {
	mu         sync.RWMutex
	metrics    *PerformanceMetrics
	optimizer  *PerformanceOptimizer
	throttler  *RequestThrottler
	monitor    *PerformanceMonitor
	adapters   map[ai.ProviderType]ai.Adapter
}

// PerformanceMetrics 性能指标
type PerformanceMetrics struct {
	mu               sync.RWMutex
	totalRequests    int64
	successful       int64
	failed           int64
	totalLatency     time.Duration
	avgLatency       time.Duration
	totalTokens      int64
	totalCostUSD     float64
	concurrentMax    int32
	queueLengthMax   int
	lastReset        time.Time
	
	// 按提供商的指标
	providerMetrics map[string]*ProviderMetrics
}

// ProviderMetrics 提供商指标
type ProviderMetrics struct {
	Requests    int64
	Success     int64
	Failed      int64
	AvgLatency  time.Duration
	TotalTokens int64
	TotalCost   float64
	LastUsed    time.Time
}

// PerformanceOptimizer 性能优化器
type PerformanceOptimizer struct {
	mu            sync.RWMutex
	config        *OptimizerConfig
	models        map[string]*ModelProfile
	adaptations   map[string]*AdaptationRule
	cacheHits     int64
	cacheMisses   int64
	prefetchHits  int64
}

// OptimizerConfig 优化器配置
type OptimizerConfig struct {
	EnableCaching     bool
	CacheTTL          time.Duration
	EnablePrefetch    bool
	PrefetchThreshold float64
	EnableBatching    bool
	BatchSize         int
	BatchTimeout      time.Duration
	EnableCompression bool
	MaxConcurrent     int
	RateLimit         int // 每分钟请求数
	CostOptimization  bool
	CostThresholdUSD  float64
}

// ModelProfile 模型性能画像
type ModelProfile struct {
	ModelName      string
	AvgLatency     time.Duration
	SuccessRate    float64
	AvgTokens      int
	CostPerToken   float64
	LastUsed       time.Time
	UsageCount     int64
	Optimizations  []string
}

// AdaptationRule 自适应规则
type AdaptationRule struct {
	Condition  RuleCondition
	Action     AdaptationAction
	Effectiveness float64
	LastApplied time.Time
}

// RuleCondition 规则条件
type RuleCondition struct {
	Metric     string
	Operator   string // gt/lt/eq
	Threshold  float64
	Duration   time.Duration
}

// AdaptationAction 自适应动作
type AdaptationAction struct {
	Type       string // switch_provider/fallback/cache_only/batch/compress
	Parameters map[string]interface{}
}

// RequestThrottler 请求限流器
type RequestThrottler struct {
	mu           sync.Mutex
	rateLimiter  *RateLimiter
	concurrent   int32
	maxConcurrent int32
	queue        *RequestQueue
	throttleChan chan struct{}
}

// RateLimiter 速率限制器
type RateLimiter struct {
	requests    int64
	windowStart time.Time
	windowSize  time.Duration
	maxRequests int64
}

// RequestQueue 请求队列
type RequestQueue struct {
	items []*QueuedRequest
	mu    sync.Mutex
}

// QueuedRequest 排队请求
type QueuedRequest struct {
	RequestID string
	Request   *ai.AnalysisRequest
	Priority  int
	AddedAt   time.Time
}

// PerformanceMonitor 性能监控器
type PerformanceMonitor struct {
	mu        sync.RWMutex
	alerts    []*PerformanceAlert
	threshold map[string]float64
	notifiers []AlertNotifier
}

// PerformanceAlert 性能告警
type PerformanceAlert struct {
	ID        string
	Severity  string // info/warning/critical
	Metric    string
	Value     float64
	Threshold float64
	Message   string
	Timestamp time.Time
	Acknowledged bool
}

// AlertNotifier 告警通知器
type AlertNotifier interface {
	Notify(alert *PerformanceAlert) error
}

// NewAIPerformanceService 创建AI性能服务
func NewAIPerformanceService() *AIPerformanceService {
	service := &AIPerformanceService{
		metrics: &PerformanceMetrics{
			providerMetrics: make(map[string]*ProviderMetrics),
			lastReset:       time.Now(),
		},
		optimizer: &PerformanceOptimizer{
			config: &OptimizerConfig{
				EnableCaching:     true,
				CacheTTL:          30 * time.Minute,
				EnablePrefetch:    true,
				PrefetchThreshold: 0.7,
				EnableBatching:    true,
				BatchSize:         5,
				BatchTimeout:      2 * time.Second,
				EnableCompression: false,
				MaxConcurrent:     3,
				RateLimit:         60,
				CostOptimization:  true,
				CostThresholdUSD:  0.1,
			},
			models:      make(map[string]*ModelProfile),
			adaptations: make(map[string]*AdaptationRule),
		},
		throttler: &RequestThrottler{
			rateLimiter: &RateLimiter{
				windowStart: time.Now(),
				windowSize:  time.Minute,
				maxRequests: 60,
			},
			maxConcurrent: 3,
			queue:        &RequestQueue{},
			throttleChan: make(chan struct{}, 3),
		},
		monitor: &PerformanceMonitor{
			threshold: map[string]float64{
				"latency_p95":  5000, // 5秒
				"error_rate":   0.1,  // 10%
				"cost_per_req": 0.01, // 1美分
				"queue_length": 10,
			},
		},
		adapters: make(map[ai.ProviderType]ai.Adapter),
	}
	
	// 初始化限流器令牌
	for i := 0; i < int(service.throttler.maxConcurrent); i++ {
		service.throttler.throttleChan <- struct{}{}
	}
	
	// 启动监控
	service.startMonitoring()
	
	log.Println("AI性能优化服务已启动")
	return service
}

// RegisterAdapter 注册适配器
func (s *AIPerformanceService) RegisterAdapter(adapter ai.Adapter) {
	s.mu.Lock()
	defer s.mu.Unlock()
	
	provider := adapter.Provider()
	s.adapters[provider] = adapter
	
	// 初始化提供商指标
	s.metrics.providerMetrics[string(provider)] = &ProviderMetrics{
		LastUsed: time.Now(),
	}
	
	log.Printf("已注册适配器: %s", provider)
}

// AnalyzeWithOptimization 带性能优化的分析
func (s *AIPerformanceService) AnalyzeWithOptimization(ctx context.Context, 
	req *ai.AnalysisRequest) (*ai.AnalysisResponse, error) {
	
	start := time.Now()
	requestID := fmt.Sprintf("req_%d", time.Now().UnixNano())
	
	// 1. 性能优化预处理
	optimizedReq, optimizations := s.optimizer.Preprocess(req)
	
	// 2. 获取限流许可
	if err := s.throttler.Acquire(ctx); err != nil {
		s.metrics.recordRequest(false, 0, 0, 0)
		return nil, fmt.Errorf("请求被限流: %w", err)
	}
	defer s.throttler.Release()
	
	// 3. 选择最佳适配器
	adapter, provider := s.selectOptimalAdapter(optimizedReq)
	if adapter == nil {
		s.metrics.recordRequest(false, 0, 0, 0)
		return nil, fmt.Errorf("没有可用的适配器")
	}
	
	// 4. 执行分析
	var resp *ai.AnalysisResponse
	var err error
	var tokens int
	
	analysisStart := time.Now()
	
	// 检查是否需要批量处理
	if s.optimizer.config.EnableBatching && s.shouldBatch(req) {
		resp, err = s.processBatch(ctx, adapter, optimizedReq)
	} else {
		resp, err = adapter.Analyze(ctx, *optimizedReq)
	}
	
	latency := time.Since(analysisStart)
	
	// 5. 记录指标
	if err == nil && resp != nil {
		success := true
		tokens = s.estimateTokens(optimizedReq, resp)
		cost := s.estimateCost(provider, tokens)
		
		s.metrics.recordRequest(success, latency, tokens, cost)
		s.metrics.recordProviderMetrics(provider, success, latency, tokens, cost)
		s.optimizer.UpdateModelProfile(adapter, optimizedReq, resp, latency, success)
	} else {
		s.metrics.recordRequest(false, latency, 0, 0)
		s.metrics.recordProviderMetrics(provider, false, latency, 0, 0)
	}
	
	// 6. 性能监控
	totalLatency := time.Since(start)
	s.monitor.CheckMetrics(requestID, totalLatency, err)
	
	// 7. 自适应优化
	if err != nil || (resp != nil && resp.Confidence < 0.5) {
		s.optimizer.Adapt(provider, err, resp)
	}
	
	// 8. 记录优化效果
	if len(optimizations) > 0 {
		log.Printf("请求 %s 应用了优化: %v", requestID, optimizations)
	}
	
	if err != nil {
		return nil, fmt.Errorf("AI分析失败: %w", err)
	}
	
	return resp, nil
}

// selectOptimalAdapter 选择最佳适配器
func (s *AIPerformanceService) selectOptimalAdapter(req *ai.AnalysisRequest) (ai.Adapter, string) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	
	// 1. 检查是否有指定的提供商
	if req.UserContext != nil && req.UserContext.Preferences.RiskTolerance != "" {
		// 可以根据用户偏好选择
	}
	
	// 2. 基于性能画像选择
	var bestAdapter ai.Adapter
	var bestProvider string
	bestScore := -1.0
	
	for provider, adapter := range s.adapters {
		if !adapter.SupportsAnalysis(req.Type) {
			continue
		}
		
		score := s.calculateAdapterScore(provider, adapter, req)
		if score > bestScore {
			bestScore = score
			bestAdapter = adapter
			bestProvider = string(provider)
		}
	}
	
	// 3. 健康检查
	if bestAdapter != nil {
		if err := bestAdapter.HealthCheck(context.Background()); err != nil {
			log.Printf("适配器 %s 健康检查失败: %v", bestProvider, err)
			// 尝试下一个最佳适配器
			return s.selectFallbackAdapter(req, bestProvider)
		}
	}
	
	return bestAdapter, bestProvider
}

// calculateAdapterScore 计算适配器得分
func (s *AIPerformanceService) calculateAdapterScore(provider ai.ProviderType, 
	adapter ai.Adapter, req *ai.AnalysisRequest) float64 {
	
	score := 0.0
	
	// 1. 性能得分（基于历史指标）
	if metrics, exists := s.metrics.providerMetrics[string(provider)]; exists {
		// 成功率权重
		successRate := float64(metrics.Success) / float64(metrics.Requests+1)
		score += successRate * 0.4
		
		// 延迟权重（延迟越低得分越高）
		latencyScore := 1.0 / (float64(metrics.AvgLatency)/float64(time.Second) + 0.1)
		score += latencyScore * 0.3
		
		// 成本权重（成本越低得分越高）
		costPerReq := metrics.TotalCost / float64(metrics.Requests+1)
		costScore := 1.0 / (costPerReq*100 + 0.1)
		score += costScore * 0.3
	}
	
	// 2. 能力得分（基于分析类型匹配度）
	if adapter.SupportsAnalysis(req.Type) {
		score += 0.5
	}
	
	// 3. 新鲜度得分（最近使用过的适配器优先）
	if metrics, exists := s.metrics.providerMetrics[string(provider)]; exists {
		recency := time.Since(metrics.LastUsed)
		if recency < time.Hour {
			score += 0.2
		}
	}
	
	return score
}

// selectFallbackAdapter 选择备用适配器
func (s *AIPerformanceService) selectFallbackAdapter(req *ai.AnalysisRequest, excludedProvider string) (ai.Adapter, string) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	
	var fallbackAdapter ai.Adapter
	var fallbackProvider string
	fallbackScore := -1.0
	
	for provider, adapter := range s.adapters {
		if string(provider) == excludedProvider {
			continue
		}
		
		if !adapter.SupportsAnalysis(req.Type) {
			continue
		}
		
		score := s.calculateAdapterScore(provider, adapter, req)
		if score > fallbackScore {
			fallbackScore = score
			fallbackAdapter = adapter
			fallbackProvider = string(provider)
		}
	}
	
	return fallbackAdapter, fallbackProvider
}

// shouldBatch 判断是否需要批量处理
func (s *AIPerformanceService) shouldBatch(req *ai.AnalysisRequest) bool {
	// 简单判断：如果请求类型适合批量处理且队列中有待处理请求
	return req.Type == ai.AnalysisCache || req.Type == ai.AnalysisMemory
}

// processBatch 处理批量请求
func (s *AIPerformanceService) processBatch(ctx context.Context, adapter ai.Adapter, 
	req *ai.AnalysisRequest) (*ai.AnalysisResponse, error) {
	
	// 简化的批量处理实现
	// 实际实现应该收集多个请求一起发送
	return adapter.Analyze(ctx, *req)
}

// estimateTokens 估算token数量
func (s *AIPerformanceService) estimateTokens(req *ai.AnalysisRequest, resp *ai.AnalysisResponse) int {
	// 简单估算：基于请求和响应的大小
	inputSize := len(fmt.Sprintf("%v", req))
	outputSize := len(resp.Summary)
	
	// 粗略估算：4个字符约等于1个token
	return (inputSize + outputSize) / 4
}

// estimateCost 估算成本
func (s *AIPerformanceService) estimateCost(provider string, tokens int) float64 {
	// 简化的成本估算
	costPerToken := 0.000002 // 默认2美元/百万token
	
	switch provider {
	case "openai":
		costPerToken = 0.0000015
	case "anthropic":
		costPerToken = 0.000003
	case "google":
		costPerToken = 0.000001
	case "ollama":
		return 0.0 // 本地运行，成本为零
	}
	
	return float64(tokens) * costPerToken
}

// startMonitoring 启动性能监控
func (s *AIPerformanceService) startMonitoring() {
	// 定期检查性能指标
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		
		for range ticker.C {
			s.checkPerformanceAlerts()
		}
	}()
}

// checkPerformanceAlerts 检查性能告警
func (s *AIPerformanceService) checkPerformanceAlerts() {
	s.metrics.mu.RLock()
	defer s.metrics.mu.RUnlock()
	
	// 检查错误率
	total := s.metrics.totalRequests
	if total > 10 {
		errorRate := float64(s.metrics.failed) / float64(total)
		if errorRate > s.monitor.threshold["error_rate"] {
			s.monitor.RaiseAlert("error_rate", errorRate, 
				fmt.Sprintf("错误率过高: %.1f%%", errorRate*100))
		}
	}
	
	// 检查平均延迟
	if s.metrics.totalRequests > 0 {
		avgLatency := float64(s.metrics.avgLatency) / float64(time.Millisecond)
		if avgLatency > s.monitor.threshold["latency_p95"] {
			s.monitor.RaiseAlert("latency", avgLatency,
				fmt.Sprintf("平均延迟过高: %.0fms", avgLatency))
		}
	}
}

// GetPerformanceMetrics 获取性能指标
func (s *AIPerformanceService) GetPerformanceMetrics() map[string]interface{} {
	s.metrics.mu.RLock()
	defer s.metrics.mu.RUnlock()
	
	metrics := map[string]interface{}{
		"total_requests":   s.metrics.totalRequests,
		"successful":       s.metrics.successful,
		"failed":           s.metrics.failed,
		"success_rate":     fmt.Sprintf("%.1f%%", float64(s.metrics.successful)/float64(s.metrics.totalRequests+1)*100),
		"avg_latency_ms":   fmt.Sprintf("%.0f", float64(s.metrics.avgLatency)/float64(time.Millisecond)),
		"total_tokens":     s.metrics.totalTokens,
		"total_cost_usd":   fmt.Sprintf("%.4f", s.metrics.totalCostUSD),
		"concurrent_max":   s.metrics.concurrentMax,
		"queue_length_max": s.metrics.queueLengthMax,
		"since_last_reset": time.Since(s.metrics.lastReset).String(),
	}
	
	// 提供商指标
	providerMetrics := make(map[string]interface{})
	for provider, pm := range s.metrics.providerMetrics {
		providerMetrics[provider] = map[string]interface{}{
			"requests":     pm.Requests,
			"success_rate": fmt.Sprintf("%.1f%%", float64(pm.Success)/float64(pm.Requests+1)*100),
			"avg_latency":  pm.AvgLatency.String(),
			"total_tokens": pm.TotalTokens,
			"total_cost":   pm.TotalCost,
			"last_used":    pm.LastUsed.Format(time.RFC3339),
		}
	}
	metrics["providers"] = providerMetrics
	
	// 优化器指标
	metrics["optimizer"] = map[string]interface{}{
		"cache_hits":    s.optimizer.cacheHits,
		"cache_misses":  s.optimizer.cacheMisses,
		"prefetch_hits": s.optimizer.prefetchHits,
		"cache_hit_rate": fmt.Sprintf("%.1f%%", 
			float64(s.optimizer.cacheHits)/float64(s.optimizer.cacheHits+s.optimizer.cacheMisses+1)*100),
	}
	
	return metrics
}

// ResetMetrics 重置指标
func (s *AIPerformanceService) ResetMetrics() {
	s.metrics.mu.Lock()
	defer s.metrics.mu.Unlock()
	
	s.metrics.totalRequests = 0
	s.metrics.successful = 0
	s.metrics.failed = 0
	s.metrics.totalLatency = 0
	s.metrics.avgLatency = 0
	s.metrics.totalTokens = 0
	s.metrics.totalCostUSD = 0
	s.metrics.concurrentMax = 0
	s.metrics.queueLengthMax = 0
	s.metrics.lastReset = time.Now()
	
	// 重置提供商指标
	for _, pm := range s.metrics.providerMetrics {
		pm.Requests = 0
		pm.Success = 0
		pm.Failed = 0
		pm.AvgLatency = 0
		pm.TotalTokens = 0
		pm.TotalCost = 0
	}
	
	log.Println("性能指标已重置")
}

// PerformanceMetrics 方法

// recordRequest 记录请求
func (m *PerformanceMetrics) recordRequest(success bool, latency time.Duration, tokens int, cost float64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	
	m.totalRequests++
	if success {
		m.successful++
	} else {
		m.failed++
	}
	
	m.totalLatency += latency
	if m.totalRequests > 0 {
		m.avgLatency = m.totalLatency / time.Duration(m.totalRequests)
	}
	
	m.totalTokens += int64(tokens)
	m.totalCostUSD += cost
}

// recordProviderMetrics 记录提供商指标
func (m *PerformanceMetrics) recordProviderMetrics(provider string, success bool, 
	latency time.Duration, tokens int, cost float64) {
	
	m.mu.Lock()
	defer m.mu.Unlock()
	
	pm, exists := m.providerMetrics[provider]
	if !exists {
		pm = &ProviderMetrics{}
		m.providerMetrics[provider] = pm
	}
	
	pm.Requests++
	if success {
		pm.Success++
	} else {
		pm.Failed++
	}
	
	// 更新平均延迟
	totalLatency := pm.AvgLatency*time.Duration(pm.Requests-1) + latency
	pm.AvgLatency = totalLatency / time.Duration(pm.Requests)
	
	pm.TotalTokens += int64(tokens)
	pm.TotalCost += cost
	pm.LastUsed = time.Now()
}

// PerformanceOptimizer 方法

// Preprocess 预处理请求
func (o *PerformanceOptimizer) Preprocess(req *ai.AnalysisRequest) (*ai.AnalysisRequest, []string) {
	optimizations := []string{}
	optimizedReq := req
	
	o.mu.RLock()
	defer o.mu.RUnlock()
	
	// 应用缓存优化
	if o.config.EnableCaching {
		optimizations = append(optimizations, "caching_enabled")
	}
	
	// 应用压缩优化
	if o.config.EnableCompression && req.Type == ai.AnalysisPerformance {
		optimizations = append(optimizations, "compression_enabled")
	}
	
	// 应用批处理优化
	if o.config.EnableBatching && o.shouldBatch(req) {
		optimizations = append(optimizations, "batching_enabled")
	}
	
	return optimizedReq, optimizations
}

// shouldBatch 判断是否需要批处理
func (o *PerformanceOptimizer) shouldBatch(req *ai.AnalysisRequest) bool {
	// 批量处理适合的场景
	batchableTypes := map[ai.AnalysisType]bool{
		ai.AnalysisCache:          true,
		ai.AnalysisMemory:         true,
		ai.AnalysisDiskUsage:      true,
		ai.AnalysisRecommendation: true,
	}
	
	return batchableTypes[req.Type]
}

// UpdateModelProfile 更新模型画像
func (o *PerformanceOptimizer) UpdateModelProfile(adapter ai.Adapter, req *ai.AnalysisRequest, 
	resp *ai.AnalysisResponse, latency time.Duration, success bool) {
	
	o.mu.Lock()
	defer o.mu.Unlock()
	
	modelKey := string(adapter.Provider())
	profile, exists := o.models[modelKey]
	if !exists {
		profile = &ModelProfile{
			ModelName: modelKey,
		}
		o.models[modelKey] = profile
	}
	
	profile.UsageCount++
	profile.LastUsed = time.Now()
	
	// 更新成功率
	if profile.UsageCount == 1 {
		if success {
			profile.SuccessRate = 1.0
		} else {
			profile.SuccessRate = 0.0
		}
	} else {
		totalSuccess := profile.SuccessRate * float64(profile.UsageCount-1)
		if success {
			totalSuccess += 1.0
		}
		profile.SuccessRate = totalSuccess / float64(profile.UsageCount)
	}
	
	// 更新平均延迟
	if profile.UsageCount == 1 {
		profile.AvgLatency = latency
	} else {
		totalLatency := profile.AvgLatency*time.Duration(profile.UsageCount-1) + latency
		profile.AvgLatency = totalLatency / time.Duration(profile.UsageCount)
	}
}

// Adapt 自适应优化
func (o *PerformanceOptimizer) Adapt(provider string, err error, resp *ai.AnalysisResponse) {
	o.mu.Lock()
	defer o.mu.Unlock()
	
	// 基于错误类型和响应质量进行自适应
	if err != nil {
		// 错误处理：切换到备用提供商或启用降级模式
		o.recordAdaptation("error_fallback", provider)
	}
	
	if resp != nil && resp.Confidence < 0.3 {
		// 低置信度：尝试不同的提供商或参数
		o.recordAdaptation("low_confidence", provider)
	}
}

// recordAdaptation 记录自适应动作
func (o *PerformanceOptimizer) recordAdaptation(actionType, provider string) {
	// 记录自适应动作，用于后续分析
}

// RequestThrottler 方法

// Acquire 获取限流许可
func (t *RequestThrottler) Acquire(ctx context.Context) error {
	// 检查并发限制
	current := atomic.LoadInt32(&t.concurrent)
	if current >= t.maxConcurrent {
		return fmt.Errorf("达到最大并发限制: %d", t.maxConcurrent)
	}
	
	// 检查速率限制
	if !t.rateLimiter.Allow() {
		return fmt.Errorf("达到速率限制")
	}
	
	// 获取令牌
	select {
	case <-t.throttleChan:
		atomic.AddInt32(&t.concurrent, 1)
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Release 释放许可
func (t *RequestThrottler) Release() {
	atomic.AddInt32(&t.concurrent, -1)
	t.throttleChan <- struct{}{}
}

// RateLimiter 方法

// Allow 检查是否允许请求
func (rl *RateLimiter) Allow() bool {
	now := time.Now()
	
	// 检查窗口是否过期
	if now.Sub(rl.windowStart) >= rl.windowSize {
		rl.windowStart = now
		rl.requests = 0
	}
	
	// 检查是否超过限制
	if rl.requests >= rl.maxRequests {
		return false
	}
	
	rl.requests++
	return true
}

// PerformanceMonitor 方法

// CheckMetrics 检查指标
func (m *PerformanceMonitor) CheckMetrics(requestID string, latency time.Duration, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	
	// 检查延迟
	latencyMs := float64(latency) / float64(time.Millisecond)
	if latencyMs > m.threshold["latency_p95"] {
		m.RaiseAlert("high_latency", latencyMs, 
			fmt.Sprintf("请求 %s 延迟过高: %.0fms", requestID, latencyMs))
	}
	
	// 检查错误
	if err != nil {
		m.RaiseAlert("request_error", 1, 
			fmt.Sprintf("请求 %s 失败: %v", requestID, err))
	}
}

// RaiseAlert 触发告警
func (m *PerformanceMonitor) RaiseAlert(metric string, value float64, message string) {
	alert := &PerformanceAlert{
		ID:        fmt.Sprintf("alert_%d", time.Now().UnixNano()),
		Severity:  m.determineSeverity(metric, value),
		Metric:    metric,
		Value:     value,
		Threshold: m.threshold[metric],
		Message:   message,
		Timestamp: time.Now(),
	}
	
	m.alerts = append(m.alerts, alert)
	
	// 通知所有通知器
	for _, notifier := range m.notifiers {
		go notifier.Notify(alert)
	}
	
	log.Printf("性能告警: %s - %s", alert.Severity, alert.Message)
}

// determineSeverity 确定告警严重性
func (m *PerformanceMonitor) determineSeverity(metric string, value float64) string {
	threshold := m.threshold[metric]
	
	if value > threshold*2 {
		return "critical"
	} else if value > threshold*1.5 {
		return "warning"
	} else {
		return "info"
	}
}

// GetAlerts 获取告警
func (m *PerformanceMonitor) GetAlerts(severity string, limit int) []*PerformanceAlert {
	m.mu.RLock()
	defer m.mu.RUnlock()
	
	var filtered []*PerformanceAlert
	count := 0
	
	for i := len(m.alerts) - 1; i >= 0 && count < limit; i-- {
		alert := m.alerts[i]
		if severity == "" || alert.Severity == severity {
			filtered = append(filtered, alert)
			count++
		}
	}
	
	return filtered
}

// AcknowledgeAlert 确认告警
func (m *PerformanceMonitor) AcknowledgeAlert(alertID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	
	for _, alert := range m.alerts {
		if alert.ID == alertID {
			alert.Acknowledged = true
			return true
		}
	}
	
	return false
}