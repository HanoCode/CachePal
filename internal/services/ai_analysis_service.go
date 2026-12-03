package services

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/HanoCode/CachePal/internal/core/ai"
	"github.com/HanoCode/CachePal/internal/core/explain"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// AIAnalysisService 提供高级AI分析功能
type AIAnalysisService struct {
	app      *application.App
	mu       sync.RWMutex
	adapters map[ai.ProviderType]ai.Adapter
	cache    *AIAnalysisCache
	feedback *FeedbackTracker
}

// AnalysisCache 分析结果缓存
type AIAnalysisCache struct {
	mu    sync.RWMutex
	items map[string]*CachedAnalysis
}

// CachedAnalysis 缓存的分析结果
type CachedAnalysis struct {
	Result     *ai.AnalysisResult
	ExpiresAt  time.Time
	HitCount   int
	LastAccess time.Time
}

// FeedbackTracker 用户反馈跟踪
type FeedbackTracker struct {
	mu       sync.RWMutex
	feedback map[string][]ai.UserFeedback
	profiles map[string]*ai.UserContext
}

// AnalysisRequestDTO 前端发起的分析请求
type AnalysisRequestDTO struct {
	Type        string              `json:"type"` // cache/memory/battery/security等
	Targets     []AnalysisTargetDTO `json:"targets,omitempty"`
	SystemInfo  *SystemInfoDTO      `json:"systemInfo,omitempty"`
	Preferences *UserPreferencesDTO `json:"preferences,omitempty"`
	Provider    string              `json:"provider,omitempty"` // 指定AI提供商
	Priority    string              `json:"priority,omitempty"` // realtime/background
}

// AnalysisTargetDTO 分析目标
type AnalysisTargetDTO struct {
	ID      string            `json:"id"`
	Type    string            `json:"type"` // file/process/startup/service
	Path    string            `json:"path,omitempty"`
	Name    string            `json:"name"`
	Size    int64             `json:"size,omitempty"`
	Metrics map[string]string `json:"metrics,omitempty"`
}

// SystemInfoDTO 系统信息传输对象
type SystemInfoDTO struct {
	OS           string  `json:"os"`
	TotalMemory  uint64  `json:"totalMemory"`
	FreeMemory   uint64  `json:"freeMemory"`
	TotalDisk    uint64  `json:"totalDisk"`
	FreeDisk     uint64  `json:"freeDisk"`
	BatteryLevel int     `json:"batteryLevel"` // -1表示未检测到
	CPUUsage     float64 `json:"cpuUsage"`
	ProcessCount int     `json:"processCount"`
}

// UserPreferencesDTO 用户偏好
type UserPreferencesDTO struct {
	Language       string `json:"language"`
	RiskTolerance  string `json:"riskTolerance"`  // conservative/balanced/aggressive
	TechnicalLevel string `json:"technicalLevel"` // beginner/intermediate/expert
	PrivacyLevel   string `json:"privacyLevel"`   // strict/balanced/permissive
}

// AnalysisResponseDTO 分析响应
type AnalysisResponseDTO struct {
	RequestID  string                 `json:"requestId"`
	Type       string                 `json:"type"`
	Summary    string                 `json:"summary"`
	Insights   []InsightDTO           `json:"insights"`
	Actions    []ActionDTO            `json:"actions"`
	Confidence float64                `json:"confidence"`
	Provider   string                 `json:"provider"`
	Cost       *CostEstimateDTO       `json:"cost,omitempty"`
	Metadata   map[string]interface{} `json:"metadata,omitempty"`
	Timestamp  time.Time              `json:"timestamp"`
}

// InsightDTO 洞察传输对象
type InsightDTO struct {
	Title       string        `json:"title"`
	Description string        `json:"description"`
	Severity    string        `json:"severity"` // info/warning/error/critical
	Category    string        `json:"category"`
	Evidence    []EvidenceDTO `json:"evidence,omitempty"`
	Confidence  float64       `json:"confidence"`
	Tags        []string      `json:"tags,omitempty"`
}

// EvidenceDTO 证据
type EvidenceDTO struct {
	Source     string  `json:"source"`
	Value      string  `json:"value"`
	Confidence float64 `json:"confidence"`
}

// ActionDTO 行动建议
type ActionDTO struct {
	ID          string       `json:"id"`
	Title       string       `json:"title"`
	Description string       `json:"description"`
	Steps       []StepDTO    `json:"steps,omitempty"`
	Benefits    []BenefitDTO `json:"benefits,omitempty"`
	Risks       []RiskDTO    `json:"risks,omitempty"`
	Confidence  float64      `json:"confidence"`
	Effort      string       `json:"effort"`   // low/medium/high
	Priority    string       `json:"priority"` // immediate/soon/later
	AutoApply   bool         `json:"autoApply,omitempty"`
}

// StepDTO 步骤
type StepDTO struct {
	Order       int      `json:"order"`
	Description string   `json:"description"`
	Command     string   `json:"command,omitempty"`
	Requires    []string `json:"requires,omitempty"`
}

// BenefitDTO 收益
type BenefitDTO struct {
	Type        string  `json:"type"` // storage/battery/performance/privacy/security
	Description string  `json:"description"`
	Estimated   string  `json:"estimated,omitempty"` // 如"500MB", "2小时"
	Confidence  float64 `json:"confidence"`
}

// RiskDTO 风险
type RiskDTO struct {
	Type        string  `json:"type"` // data-loss/stability/privacy/performance
	Description string  `json:"description"`
	Severity    string  `json:"severity"` // low/medium/high/critical
	Probability float64 `json:"probability"`
	Mitigation  string  `json:"mitigation,omitempty"`
}

// CostEstimateDTO 成本估算
type CostEstimateDTO struct {
	InputTokens  int     `json:"inputTokens"`
	OutputTokens int     `json:"outputTokens"`
	CostUSD      float64 `json:"costUSD"`
	LatencyMS    int     `json:"latencyMS"`
}

// FeedbackDTO 用户反馈
type FeedbackDTO struct {
	AnalysisID  string `json:"analysisId"`
	ActionID    string `json:"actionId,omitempty"`
	Helpfulness int    `json:"helpfulness"` // 1-5
	Comments    string `json:"comments,omitempty"`
	Applied     bool   `json:"applied,omitempty"`
}

// NewAIAnalysisService 创建AI分析服务
func NewAIAnalysisService(app *application.App) *AIAnalysisService {
	return &AIAnalysisService{
		app:      app,
		adapters: make(map[ai.ProviderType]ai.Adapter),
		cache: &AIAnalysisCache{
			items: make(map[string]*CachedAnalysis),
		},
		feedback: &FeedbackTracker{
			feedback: make(map[string][]ai.UserFeedback),
			profiles: make(map[string]*ai.UserContext),
		},
	}
}

// RegisterAdapter 注册AI适配器
func (s *AIAnalysisService) RegisterAdapter(adapter ai.Adapter) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.adapters[adapter.Provider()] = adapter
}

// Analyze 执行AI分析
func (s *AIAnalysisService) Analyze(ctx context.Context, req AnalysisRequestDTO) (*AnalysisResponseDTO, error) {
	// 1. 验证请求
	if err := s.validateRequest(req); err != nil {
		return nil, err
	}

	// 2. 检查缓存
	cacheKey := s.generateCacheKey(req)
	if cached := s.getCachedAnalysis(cacheKey); cached != nil {
		return s.convertToDTO(cached), nil
	}

	// 3. 选择适配器
	adapter, err := s.selectAdapter(req.Provider, ai.AnalysisType(req.Type))
	if err != nil {
		return nil, err
	}

	// 4. 构建分析请求
	aiReq, err := s.buildAIRequest(req)
	if err != nil {
		return nil, err
	}

	// 5. 执行分析
	start := time.Now()
	resp, err := adapter.Analyze(ctx, *aiReq)
	if err != nil {
		log.Printf("AI分析失败: %v", err)
		return nil, fmt.Errorf("AI分析失败: %w", err)
	}

	// 6. 创建分析结果
	result := &ai.AnalysisResult{
		ID:        cacheKey,
		Timestamp: time.Now(),
		Type:      ai.AnalysisType(req.Type),
		Request:   *aiReq,
		Response:  *resp,
	}

	// 7. 缓存结果
	s.cacheAnalysis(cacheKey, result)

	// 8. 记录性能指标
	duration := time.Since(start)
	log.Printf("AI分析完成: 类型=%s, 提供商=%s, 耗时=%v", req.Type, adapter.Provider(), duration)

	// 9. 转换为DTO
	return s.convertToDTO(result), nil
}

// AnalyzeMultiple 批量分析
func (s *AIAnalysisService) AnalyzeMultiple(ctx context.Context, requests []AnalysisRequestDTO) (map[string]*AnalysisResponseDTO, error) {
	results := make(map[string]*AnalysisResponseDTO)
	var mu sync.Mutex
	var wg sync.WaitGroup
	errChan := make(chan error, len(requests))

	for _, req := range requests {
		wg.Add(1)
		go func(req AnalysisRequestDTO) {
			defer wg.Done()

			resp, err := s.Analyze(ctx, req)
			if err != nil {
				errChan <- fmt.Errorf("分析请求失败: %w", err)
				return
			}

			mu.Lock()
			results[req.Type] = resp
			mu.Unlock()
		}(req)
	}

	wg.Wait()
	close(errChan)

	// 检查错误
	var errors []error
	for err := range errChan {
		errors = append(errors, err)
	}

	if len(errors) > 0 {
		return results, fmt.Errorf("%d个分析失败", len(errors))
	}

	return results, nil
}

// SubmitFeedback 提交用户反馈
func (s *AIAnalysisService) SubmitFeedback(feedback FeedbackDTO) error {
	// 记录反馈
	s.feedback.recordFeedback(feedback)

	// 更新用户画像
	s.feedback.updateUserProfile(feedback)

	// 如果反馈负面，触发重新分析
	if feedback.Helpfulness < 3 {
		go s.triggerReanalysis(feedback.AnalysisID)
	}

	// 发送事件通知
	_ = s.app.Event.Emit("ai:feedback:submitted", map[string]interface{}{
		"analysisId":  feedback.AnalysisID,
		"helpfulness": feedback.Helpfulness,
	})

	return nil
}

// GetAnalysisHistory 获取分析历史
func (s *AIAnalysisService) GetAnalysisHistory(limit int) ([]*AnalysisResponseDTO, error) {
	s.cache.mu.RLock()
	defer s.cache.mu.RUnlock()

	var results []*AnalysisResponseDTO
	count := 0

	// 按最后访问时间排序
	for _, cached := range s.cache.items {
		if count >= limit {
			break
		}
		results = append(results, s.convertToDTO(cached.Result))
		count++
	}

	return results, nil
}

// ClearCache 清除缓存
func (s *AIAnalysisService) ClearCache() int {
	s.cache.mu.Lock()
	defer s.cache.mu.Unlock()

	count := len(s.cache.items)
	s.cache.items = make(map[string]*CachedAnalysis)

	log.Printf("已清除%d个分析缓存", count)
	return count
}

// GetAvailableProviders 获取可用的AI提供商
func (s *AIAnalysisService) GetAvailableProviders() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var providers []string
	for provider := range s.adapters {
		providers = append(providers, string(provider))
	}

	return providers
}

// HealthCheck 检查所有适配器健康状态
func (s *AIAnalysisService) HealthCheck(ctx context.Context) map[string]string {
	s.mu.RLock()
	defer s.mu.RUnlock()

	status := make(map[string]string)
	for provider, adapter := range s.adapters {
		if err := adapter.HealthCheck(ctx); err != nil {
			status[string(provider)] = fmt.Sprintf("unhealthy: %v", err)
		} else {
			status[string(provider)] = "healthy"
		}
	}

	return status
}

// 内部方法

func (s *AIAnalysisService) validateRequest(req AnalysisRequestDTO) error {
	if req.Type == "" {
		return fmt.Errorf("分析类型不能为空")
	}

	// 验证分析类型
	validTypes := map[string]bool{
		"cache":          true,
		"memory":         true,
		"battery":        true,
		"startup":        true,
		"security":       true,
		"performance":    true,
		"disk_usage":     true,
		"privacy":        true,
		"recommendation": true,
	}

	if !validTypes[req.Type] {
		return fmt.Errorf("不支持的分析类型: %s", req.Type)
	}

	return nil
}

func (s *AIAnalysisService) generateCacheKey(req AnalysisRequestDTO) string {
	// 基于请求内容生成缓存键
	data, _ := json.Marshal(req)
	return fmt.Sprintf("%x", data)[:32]
}

func (s *AIAnalysisService) getCachedAnalysis(key string) *ai.AnalysisResult {
	s.cache.mu.RLock()
	defer s.cache.mu.RUnlock()

	if cached, exists := s.cache.items[key]; exists {
		if time.Now().Before(cached.ExpiresAt) {
			cached.HitCount++
			cached.LastAccess = time.Now()
			return cached.Result
		}
		// 缓存过期，删除
		delete(s.cache.items, key)
	}

	return nil
}

func (s *AIAnalysisService) cacheAnalysis(key string, result *ai.AnalysisResult) {
	s.cache.mu.Lock()
	defer s.cache.mu.Unlock()

	// 设置缓存过期时间（默认1小时）
	expiresAt := time.Now().Add(time.Hour)

	// 对于性能相关分析，缓存时间更短
	if result.Type == ai.AnalysisPerformance || result.Type == ai.AnalysisMemory {
		expiresAt = time.Now().Add(15 * time.Minute)
	}

	s.cache.items[key] = &CachedAnalysis{
		Result:     result,
		ExpiresAt:  expiresAt,
		HitCount:   1,
		LastAccess: time.Now(),
	}

	// 限制缓存大小
	if len(s.cache.items) > 100 {
		s.cleanupCache()
	}
}

func (s *AIAnalysisService) cleanupCache() {
	// 删除最旧或命中率最低的缓存项
	var oldestKey string
	var oldestTime time.Time

	for key, cached := range s.cache.items {
		if oldestTime.IsZero() || cached.LastAccess.Before(oldestTime) {
			oldestTime = cached.LastAccess
			oldestKey = key
		}
	}

	// 删除最旧的项
	if oldestKey != "" {
		delete(s.cache.items, oldestKey)
	}
}

func (s *AIAnalysisService) selectAdapter(requestedProvider string, analysisType ai.AnalysisType) (ai.Adapter, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	// 如果指定了提供商
	if requestedProvider != "" {
		providerType := ai.ProviderType(requestedProvider)
		if adapter, exists := s.adapters[providerType]; exists {
			if adapter.SupportsAnalysis(analysisType) {
				return adapter, nil
			}
			return nil, fmt.Errorf("提供商%s不支持%s分析", requestedProvider, analysisType)
		}
		return nil, fmt.Errorf("提供商%s未注册", requestedProvider)
	}

	// 自动选择：优先选择支持该分析类型且健康的适配器
	for _, adapter := range s.adapters {
		if adapter.SupportsAnalysis(analysisType) {
			// 简单健康检查
			if err := adapter.HealthCheck(context.Background()); err == nil {
				return adapter, nil
			}
		}
	}

	// 如果没有健康的适配器，返回第一个支持的
	for _, adapter := range s.adapters {
		if adapter.SupportsAnalysis(analysisType) {
			return adapter, nil
		}
	}

	return nil, fmt.Errorf("没有可用的AI适配器支持%s分析", analysisType)
}

func (s *AIAnalysisService) buildAIRequest(req AnalysisRequestDTO) (*ai.AnalysisRequest, error) {
	// 转换元数据
	var meta explain.Meta
	if len(req.Targets) > 0 {
		target := req.Targets[0]
		meta = explain.Meta{
			Name:      target.Name,
			Kind:      target.Type,
			SizeMB:    target.Size / (1024 * 1024),
			ItemCount: 1,
			AgeDays:   7, // 默认值
		}
	}

	// 构建系统信息
	var sysInfo *ai.SystemInfo
	if req.SystemInfo != nil {
		sysInfo = &ai.SystemInfo{
			OS:           req.SystemInfo.OS,
			TotalMemory:  req.SystemInfo.TotalMemory,
			FreeMemory:   req.SystemInfo.FreeMemory,
			TotalDisk:    req.SystemInfo.TotalDisk,
			FreeDisk:     req.SystemInfo.FreeDisk,
			BatteryLevel: req.SystemInfo.BatteryLevel,
			CPUUsage:     req.SystemInfo.CPUUsage,
		}
	}

	// 构建用户上下文
	var userContext *ai.UserContext
	if req.Preferences != nil {
		userContext = &ai.UserContext{
			Preferences: ai.UserPreferences{
				Language:       req.Preferences.Language,
				RiskTolerance:  req.Preferences.RiskTolerance,
				TechnicalLevel: req.Preferences.TechnicalLevel,
				PrivacyLevel:   req.Preferences.PrivacyLevel,
			},
		}
	}

	return &ai.AnalysisRequest{
		Type:        ai.AnalysisType(req.Type),
		Metadata:    meta,
		SystemInfo:  sysInfo,
		UserContext: userContext,
	}, nil
}

func (s *AIAnalysisService) convertToDTO(result *ai.AnalysisResult) *AnalysisResponseDTO {
	resp := result.Response

	// 转换洞察
	insights := make([]InsightDTO, 0, len(resp.Insights))
	for _, insight := range resp.Insights {
		evidence := make([]EvidenceDTO, 0, len(insight.Evidence))
		for _, ev := range insight.Evidence {
			evidence = append(evidence, EvidenceDTO{
				Source:     ev.Source,
				Value:      ev.Value,
				Confidence: ev.Confidence,
			})
		}

		insights = append(insights, InsightDTO{
			Title:       insight.Title,
			Description: insight.Description,
			Severity:    insight.Severity,
			Category:    insight.Category,
			Evidence:    evidence,
			Confidence:  0,
		})
	}

	// 转换行动
	actions := make([]ActionDTO, 0, len(resp.Actions))
	for _, action := range resp.Actions {
		steps := make([]StepDTO, 0, len(action.Steps))
		for _, step := range action.Steps {
			steps = append(steps, StepDTO{
				Order:       step.Order,
				Description: step.Description,
				Command:     step.Command,
				Requires:    step.Requires,
			})
		}

		benefits := make([]BenefitDTO, 0, len(action.Benefits))
		for _, benefit := range action.Benefits {
			benefits = append(benefits, BenefitDTO{
				Type:        benefit.Type,
				Description: benefit.Description,
				Estimated:   benefit.Estimated,
				Confidence:  benefit.Confidence,
			})
		}

		risks := make([]RiskDTO, 0, len(action.Risks))
		for _, risk := range action.Risks {
			risks = append(risks, RiskDTO{
				Type:        risk.Type,
				Description: risk.Description,
				Severity:    risk.Severity,
				Probability: risk.Probability,
				Mitigation:  risk.Mitigation,
			})
		}

		actions = append(actions, ActionDTO{
			ID:          action.ID,
			Title:       action.Title,
			Description: action.Description,
			Steps:       steps,
			Benefits:    benefits,
			Risks:       risks,
			Confidence:  action.Confidence,
			Effort:      action.Effort,
			Priority:    action.Priority,
		})
	}

	return &AnalysisResponseDTO{
		RequestID:  result.ID,
		Type:       string(result.Type),
		Summary:    resp.Summary,
		Insights:   insights,
		Actions:    actions,
		Confidence: resp.Confidence,
		Provider:   "ai", // 实际应从适配器获取
		Metadata:   resp.Metadata,
		Timestamp:  result.Timestamp,
	}
}

func (ft *FeedbackTracker) recordFeedback(feedback FeedbackDTO) {
	ft.mu.Lock()
	defer ft.mu.Unlock()

	key := feedback.AnalysisID
	aiFeedback := ai.UserFeedback{
		Timestamp:   time.Now(),
		ItemID:      feedback.ActionID,
		Suggestion:  "用户反馈",
		Helpfulness: feedback.Helpfulness,
		Comments:    feedback.Comments,
	}

	ft.feedback[key] = append(ft.feedback[key], aiFeedback)
}

func (ft *FeedbackTracker) updateUserProfile(feedback FeedbackDTO) {
	// 根据反馈更新用户画像
	// 简略实现
}

func (s *AIAnalysisService) triggerReanalysis(analysisID string) {
	// 根据负面反馈触发重新分析
	log.Printf("触发重新分析: %s", analysisID)
	// 实现重新分析逻辑
}
