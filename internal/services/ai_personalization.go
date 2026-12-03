package services

import (
	"encoding/json"
	"fmt"
	"log"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/HanoCode/CachePal/internal/core/ai"
)

// PersonalizationService 个性化学习服务
type PersonalizationService struct {
	mu         sync.RWMutex
	profiles   map[string]*UserProfile // key: userID
	models     map[string]*LearningModel
	feedbackDB *FeedbackDatabase
}

// UserProfile 用户画像
type UserProfile struct {
	UserID    string
	CreatedAt time.Time
	UpdatedAt time.Time

	// 基础信息
	Preferences ai.UserPreferences
	Behavior    ai.UserBehavior
	RiskProfile ai.RiskProfile

	// 学习数据
	AnalysisStats AnalysisStatistics
	FeatureUsage  map[string]FeatureUsage
	Patterns      []UsagePattern

	// 个性化配置
	CustomRules     []CustomRule
	Recommendations []PersonalizedRecommendation

	// 元数据
	Version    int
	Confidence float64 // 画像置信度 0-1
}

// AnalysisStatistics 分析统计
type AnalysisStatistics struct {
	TotalAnalyses   int
	Successful      int
	Failed          int
	AvgHelpfulness  float64
	AppliedActions  int
	RecoveredItems  int
	RegretDeletions int
	TotalSavings    uint64 // 字节
}

// FeatureUsage 功能使用统计
type FeatureUsage struct {
	Feature     string
	UseCount    int
	LastUsed    time.Time
	SuccessRate float64
	AvgTime     time.Duration
	Rating      float64 // 用户评分
}

// UsagePattern 使用模式
type UsagePattern struct {
	PatternType string // weekly/daily/hourly
	PeakHours   []int
	CommonTypes []string // 常用分析类型
	AvgDuration time.Duration
	Consistency float64 // 模式一致性 0-1
}

// CustomRule 自定义规则
type CustomRule struct {
	ID            string
	Condition     PersonalizationRuleCondition
	Action        RuleAction
	CreatedAt     time.Time
	LastUsed      time.Time
	Effectiveness float64 // 规则效果 0-1
	Enabled       bool
}

// RuleCondition 规则条件
type PersonalizationRuleCondition struct {
	Field    string
	Operator string // eq/gt/lt/contains
	Value    string
	Logic    string // and/or
}

// RuleAction 规则动作
type RuleAction struct {
	Type   string // skip/prioritize/notify/auto
	Params map[string]string
}

// PersonalizedRecommendation 个性化推荐
type PersonalizedRecommendation struct {
	ID            string
	Type          string
	Target        string
	Reason        string
	Confidence    float64
	Priority      string // high/medium/low
	ShownCount    int
	Accepted      bool
	AcceptedAt    *time.Time
	Effectiveness *float64
}

// LearningModel 学习模型
type LearningModel struct {
	ModelType  string
	Version    string
	TrainedAt  time.Time
	Accuracy   float64
	Features   []string
	Parameters map[string]float64
	LastUsed   time.Time
}

// FeedbackDatabase 反馈数据库
type FeedbackDatabase struct {
	mu       sync.RWMutex
	feedback map[string][]*FeedbackRecord
}

// FeedbackRecord 反馈记录
type FeedbackRecord struct {
	ID          string
	AnalysisID  string
	ActionID    string
	UserID      string
	Helpfulness int // 1-5
	Comments    string
	Applied     bool
	Outcome     string // positive/negative/neutral
	Timestamp   time.Time
	Metadata    map[string]interface{}
}

// NewPersonalizationService 创建个性化服务
func NewPersonalizationService() *PersonalizationService {
	return &PersonalizationService{
		profiles: make(map[string]*UserProfile),
		models:   make(map[string]*LearningModel),
		feedbackDB: &FeedbackDatabase{
			feedback: make(map[string][]*FeedbackRecord),
		},
	}
}

// InitializeUserProfile 初始化用户画像
func (ps *PersonalizationService) InitializeUserProfile(userID string, preferences ai.UserPreferences) (*UserProfile, error) {
	ps.mu.Lock()
	defer ps.mu.Unlock()

	now := time.Now()
	profile := &UserProfile{
		UserID:      userID,
		CreatedAt:   now,
		UpdatedAt:   now,
		Preferences: preferences,
		Behavior: ai.UserBehavior{
			CleaningFrequency: "weekly",
			CommonActions:     []string{},
			IgnoredItems:      []string{},
			FavoriteFeatures:  []string{},
		},
		RiskProfile: ai.RiskProfile{
			DeletionMistakes: 0,
			RegretRate:       0.0,
			RecoveryUsage:    0,
		},
		AnalysisStats:   AnalysisStatistics{},
		FeatureUsage:    make(map[string]FeatureUsage),
		Patterns:        []UsagePattern{},
		CustomRules:     []CustomRule{},
		Recommendations: []PersonalizedRecommendation{},
		Version:         1,
		Confidence:      0.1, // 初始低置信度
	}

	ps.profiles[userID] = profile

	// 初始化默认功能使用统计
	defaultFeatures := []string{"cache_analysis", "memory_analysis", "security_scan", "cleanup"}
	for _, feature := range defaultFeatures {
		profile.FeatureUsage[feature] = FeatureUsage{
			Feature:     feature,
			UseCount:    0,
			LastUsed:    time.Time{},
			SuccessRate: 0.0,
			AvgTime:     0,
			Rating:      3.0, // 默认评分
		}
	}

	log.Printf("已初始化用户画像: %s", userID)
	return profile, nil
}

// RecordAnalysis 记录分析行为
func (ps *PersonalizationService) RecordAnalysis(userID string, analysisType string,
	duration time.Duration, success bool, result *ai.AnalysisResult) error {

	ps.mu.Lock()
	defer ps.mu.Unlock()

	profile, exists := ps.profiles[userID]
	if !exists {
		return fmt.Errorf("用户画像不存在: %s", userID)
	}

	// 更新分析统计
	profile.AnalysisStats.TotalAnalyses++
	if success {
		profile.AnalysisStats.Successful++
	} else {
		profile.AnalysisStats.Failed++
	}

	// 更新功能使用统计
	if usage, exists := profile.FeatureUsage[analysisType]; exists {
		usage.UseCount++
		usage.LastUsed = time.Now()
		if success {
			usage.SuccessRate = (usage.SuccessRate*float64(usage.UseCount-1) + 1.0) / float64(usage.UseCount)
		} else {
			usage.SuccessRate = (usage.SuccessRate*float64(usage.UseCount-1) + 0.0) / float64(usage.UseCount)
		}
		usage.AvgTime = (usage.AvgTime*time.Duration(usage.UseCount-1) + duration) / time.Duration(usage.UseCount)
		profile.FeatureUsage[analysisType] = usage
	} else {
		// 新功能
		successRate := 0.0
		if success {
			successRate = 1.0
		}
		profile.FeatureUsage[analysisType] = FeatureUsage{
			Feature:     analysisType,
			UseCount:    1,
			LastUsed:    time.Now(),
			SuccessRate: successRate,
			AvgTime:     duration,
			Rating:      3.0,
		}
	}

	// 如果分析结果包含应用的动作
	if result != nil && result.Applied {
		profile.AnalysisStats.AppliedActions++
		if result.Response.Summary != "" {
			// 简单解析节省空间
			if strings.Contains(result.Response.Summary, "MB") || strings.Contains(result.Response.Summary, "GB") {
				// 记录可能的节省
				profile.AnalysisStats.TotalSavings += 100 * 1024 * 1024 // 简化估算
			}
		}
	}

	// 更新模式检测
	ps.updateUsagePatterns(profile, analysisType, duration)

	// 更新画像置信度
	profile.Confidence = ps.calculateProfileConfidence(profile)
	profile.UpdatedAt = time.Now()
	profile.Version++

	return nil
}

// RecordFeedback 记录用户反馈
func (ps *PersonalizationService) RecordFeedback(userID string, feedback *FeedbackRecord) error {
	ps.feedbackDB.mu.Lock()
	defer ps.feedbackDB.mu.Unlock()

	feedback.ID = fmt.Sprintf("fb_%d", time.Now().UnixNano())
	feedback.UserID = userID
	feedback.Timestamp = time.Now()

	// 存储反馈
	ps.feedbackDB.feedback[userID] = append(ps.feedbackDB.feedback[userID], feedback)

	// 更新用户画像
	ps.mu.Lock()
	defer ps.mu.Unlock()

	profile, exists := ps.profiles[userID]
	if !exists {
		return nil // 画像不存在，仅存储反馈
	}

	// 更新分析统计
	if feedback.Helpfulness > 0 {
		total := profile.AnalysisStats.AvgHelpfulness * float64(profile.AnalysisStats.TotalAnalyses-1)
		profile.AnalysisStats.AvgHelpfulness = (total + float64(feedback.Helpfulness)) / float64(profile.AnalysisStats.TotalAnalyses)
	}

	if feedback.Applied {
		profile.AnalysisStats.AppliedActions++
	}

	// 更新风险画像
	if feedback.Outcome == "negative" {
		profile.RiskProfile.RegretRate = (profile.RiskProfile.RegretRate*float64(profile.AnalysisStats.AppliedActions-1) + 1.0) / float64(profile.AnalysisStats.AppliedActions)
		profile.RiskProfile.DeletionMistakes++
	} else if feedback.Outcome == "positive" && strings.Contains(feedback.Comments, "recover") {
		profile.RiskProfile.RecoveryUsage++
	}

	// 学习反馈模式
	ps.learnFromFeedback(profile, feedback)

	// 更新推荐效果
	ps.updateRecommendationEffectiveness(profile, feedback)

	profile.UpdatedAt = time.Now()
	profile.Version++

	return nil
}

// GetPersonalizedAnalysis 获取个性化分析配置
func (ps *PersonalizationService) GetPersonalizedAnalysis(userID string, analysisType string) (*ai.AnalysisRequest, error) {
	ps.mu.RLock()
	defer ps.mu.RUnlock()

	profile, exists := ps.profiles[userID]
	if !exists || profile.Confidence < 0.3 {
		// 置信度不足，返回默认配置
		return &ai.AnalysisRequest{
			Type: ai.AnalysisType(analysisType),
		}, nil
	}

	// 基于用户画像定制分析请求
	req := &ai.AnalysisRequest{
		Type: ai.AnalysisType(analysisType),
		UserContext: &ai.UserContext{
			Preferences: profile.Preferences,
			Behavior:    profile.Behavior,
			RiskProfile: profile.RiskProfile,
		},
	}

	// 添加历史反馈
	if feedbacks, exists := ps.feedbackDB.feedback[userID]; exists {
		aiFeedbacks := make([]ai.UserFeedback, 0, len(feedbacks))
		for _, fb := range feedbacks {
			if fb.AnalysisID != "" {
				aiFeedbacks = append(aiFeedbacks, ai.UserFeedback{
					Timestamp:   fb.Timestamp,
					ItemID:      fb.ActionID,
					Suggestion:  "历史反馈",
					Helpfulness: fb.Helpfulness,
					Comments:    fb.Comments,
				})
			}
		}
		req.UserContext.Feedback = aiFeedbacks
	}

	// 应用自定义规则
	ps.applyCustomRules(profile, req)

	return req, nil
}

// GenerateRecommendations 生成个性化推荐
func (ps *PersonalizationService) GenerateRecommendations(userID string) ([]PersonalizedRecommendation, error) {
	ps.mu.RLock()
	defer ps.mu.RUnlock()

	profile, exists := ps.profiles[userID]
	if !exists || profile.Confidence < 0.2 {
		return []PersonalizedRecommendation{}, nil
	}

	var recommendations []PersonalizedRecommendation

	// 1. 基于使用模式推荐
	patterns := ps.analyzeUsagePatterns(profile)
	for _, pattern := range patterns {
		if pattern.Consistency > 0.7 {
			rec := PersonalizedRecommendation{
				ID:         fmt.Sprintf("rec_pattern_%d", time.Now().UnixNano()),
				Type:       "usage_pattern",
				Target:     strings.Join(pattern.CommonTypes, ","),
				Reason:     fmt.Sprintf("检测到稳定的%s使用模式", pattern.PatternType),
				Confidence: pattern.Consistency,
				Priority:   "medium",
				ShownCount: 0,
			}
			recommendations = append(recommendations, rec)
		}
	}

	// 2. 基于功能使用推荐
	underusedFeatures := ps.findUnderusedFeatures(profile)
	for _, feature := range underusedFeatures {
		rec := PersonalizedRecommendation{
			ID:         fmt.Sprintf("rec_feature_%s", feature),
			Type:       "feature_discovery",
			Target:     feature,
			Reason:     "您可能对这个功能感兴趣",
			Confidence: 0.6,
			Priority:   "low",
			ShownCount: 0,
		}
		recommendations = append(recommendations, rec)
	}

	// 3. 基于风险画像推荐
	if profile.RiskProfile.RegretRate > 0.3 {
		rec := PersonalizedRecommendation{
			ID:         "rec_risk_management",
			Type:       "risk_adjustment",
			Target:     "risk_tolerance",
			Reason:     fmt.Sprintf("检测到较高的后悔率(%.1f%%)，建议调整风险偏好", profile.RiskProfile.RegretRate*100),
			Confidence: math.Min(profile.RiskProfile.RegretRate+0.2, 0.9),
			Priority:   "high",
			ShownCount: 0,
		}
		recommendations = append(recommendations, rec)
	}

	// 4. 基于节省潜力推荐
	if profile.AnalysisStats.TotalSavings > 1*1024*1024*1024 { // 超过1GB
		savingsGB := float64(profile.AnalysisStats.TotalSavings) / (1024 * 1024 * 1024)
		rec := PersonalizedRecommendation{
			ID:         "rec_savings_summary",
			Type:       "achievement",
			Target:     "cleanup",
			Reason:     fmt.Sprintf("您已累计节省 %.1f GB 空间", savingsGB),
			Confidence: 1.0,
			Priority:   "low",
			ShownCount: 0,
		}
		recommendations = append(recommendations, rec)
	}

	// 过滤已显示过的推荐
	filteredRecs := ps.filterRecommendations(profile, recommendations)

	// 排序：优先级 > 置信度 > 类型
	sort.Slice(filteredRecs, func(i, j int) bool {
		if filteredRecs[i].Priority != filteredRecs[j].Priority {
			priorityOrder := map[string]int{"high": 3, "medium": 2, "low": 1}
			return priorityOrder[filteredRecs[i].Priority] > priorityOrder[filteredRecs[j].Priority]
		}
		if filteredRecs[i].Confidence != filteredRecs[j].Confidence {
			return filteredRecs[i].Confidence > filteredRecs[j].Confidence
		}
		return filteredRecs[i].Type < filteredRecs[j].Type
	})

	// 限制数量
	if len(filteredRecs) > 5 {
		filteredRecs = filteredRecs[:5]
	}

	return filteredRecs, nil
}

// CreateCustomRule 创建自定义规则
func (ps *PersonalizationService) CreateCustomRule(userID string, condition PersonalizationRuleCondition, action RuleAction) (*CustomRule, error) {
	ps.mu.Lock()
	defer ps.mu.Unlock()

	profile, exists := ps.profiles[userID]
	if !exists {
		return nil, fmt.Errorf("用户画像不存在")
	}

	rule := CustomRule{
		ID:            fmt.Sprintf("rule_%d", time.Now().UnixNano()),
		Condition:     condition,
		Action:        action,
		CreatedAt:     time.Now(),
		LastUsed:      time.Time{},
		Effectiveness: 0.5, // 初始效果
		Enabled:       true,
	}

	profile.CustomRules = append(profile.CustomRules, rule)
	profile.UpdatedAt = time.Now()
	profile.Version++

	return &rule, nil
}

// 内部方法

func (ps *PersonalizationService) updateUsagePatterns(profile *UserProfile, analysisType string, duration time.Duration) {
	now := time.Now()
	hour := now.Hour()

	// 查找或创建模式
	var pattern *UsagePattern
	for i := range profile.Patterns {
		if profile.Patterns[i].PatternType == "hourly" {
			pattern = &profile.Patterns[i]
			break
		}
	}

	if pattern == nil {
		pattern = &UsagePattern{
			PatternType: "hourly",
			PeakHours:   []int{},
			CommonTypes: []string{},
			AvgDuration: 0,
			Consistency: 0.0,
		}
		profile.Patterns = append(profile.Patterns, *pattern)
		pattern = &profile.Patterns[len(profile.Patterns)-1]
	}

	// 更新高峰时段
	if !containsInt(pattern.PeakHours, hour) {
		pattern.PeakHours = append(pattern.PeakHours, hour)
		sort.Ints(pattern.PeakHours)
	}

	// 更新常用类型
	if !containsString(pattern.CommonTypes, analysisType) {
		pattern.CommonTypes = append(pattern.CommonTypes, analysisType)
	}

	// 更新平均时长
	totalPatterns := len(profile.Patterns)
	if totalPatterns > 0 {
		pattern.AvgDuration = (pattern.AvgDuration*time.Duration(totalPatterns-1) + duration) / time.Duration(totalPatterns)
	}

	// 简单计算一致性（基于使用时间分布）
	if len(pattern.PeakHours) > 0 {
		hourCount := make(map[int]int)
		for _, h := range pattern.PeakHours {
			hourCount[h]++
		}

		// 计算峰值集中度
		maxCount := 0
		for _, count := range hourCount {
			if count > maxCount {
				maxCount = count
			}
		}
		pattern.Consistency = float64(maxCount) / float64(len(pattern.PeakHours))
	}
}

func (ps *PersonalizationService) calculateProfileConfidence(profile *UserProfile) float64 {
	// 基于数据量和一致性计算置信度
	var confidence float64

	// 数据量贡献
	dataPoints := profile.AnalysisStats.TotalAnalyses
	dataConfidence := math.Min(float64(dataPoints)/50.0, 1.0) * 0.4

	// 一致性贡献
	patternConsistency := 0.0
	if len(profile.Patterns) > 0 {
		for _, pattern := range profile.Patterns {
			patternConsistency += pattern.Consistency
		}
		patternConsistency /= float64(len(profile.Patterns))
	}
	patternConfidence := patternConsistency * 0.3

	// 反馈质量贡献
	feedbackConfidence := 0.0
	if profile.AnalysisStats.TotalAnalyses > 0 {
		feedbackRatio := float64(len(ps.feedbackDB.feedback[profile.UserID])) / float64(profile.AnalysisStats.TotalAnalyses)
		feedbackConfidence = math.Min(feedbackRatio, 1.0) * 0.3
	}

	confidence = dataConfidence + patternConfidence + feedbackConfidence
	return math.Min(confidence, 1.0)
}

func (ps *PersonalizationService) learnFromFeedback(profile *UserProfile, feedback *FeedbackRecord) {
	// 简单学习：根据反馈调整功能评分
	if feedback.ActionID != "" {
		// 解析动作类型
		parts := strings.Split(feedback.ActionID, "_")
		if len(parts) > 0 {
			actionType := parts[0]
			if usage, exists := profile.FeatureUsage[actionType]; exists {
				// 根据帮助性调整评分
				adjustment := float64(feedback.Helpfulness-3) * 0.1 // ±0.2
				usage.Rating = math.Max(1.0, math.Min(5.0, usage.Rating+adjustment))
				profile.FeatureUsage[actionType] = usage
			}
		}
	}
}

func (ps *PersonalizationService) updateRecommendationEffectiveness(profile *UserProfile, feedback *FeedbackRecord) {
	// 更新推荐效果
	for i, rec := range profile.Recommendations {
		if rec.ID == feedback.AnalysisID || strings.Contains(feedback.Comments, rec.Target) {
			effectiveness := 0.5 // 默认
			if feedback.Helpfulness >= 4 {
				effectiveness = 0.8
			} else if feedback.Helpfulness <= 2 {
				effectiveness = 0.2
			}

			profile.Recommendations[i].Effectiveness = &effectiveness
			if feedback.Applied {
				acceptedAt := feedback.Timestamp
				profile.Recommendations[i].Accepted = true
				profile.Recommendations[i].AcceptedAt = &acceptedAt
			}
			break
		}
	}
}

func (ps *PersonalizationService) analyzeUsagePatterns(profile *UserProfile) []UsagePattern {
	// 返回当前检测到的模式
	return profile.Patterns
}

func (ps *PersonalizationService) findUnderusedFeatures(profile *UserProfile) []string {
	var underused []string
	threshold := 3 // 使用次数阈值

	for feature, usage := range profile.FeatureUsage {
		if usage.UseCount <= threshold && usage.Rating >= 3.0 {
			// 使用少但评分不差的功能
			underused = append(underused, feature)
		}
	}

	return underused
}

func (ps *PersonalizationService) filterRecommendations(profile *UserProfile, recommendations []PersonalizedRecommendation) []PersonalizedRecommendation {
	var filtered []PersonalizedRecommendation

	for _, rec := range recommendations {
		// 检查是否已显示过多次
		if rec.ShownCount > 3 {
			continue
		}

		// 检查是否已接受过类似推荐
		alreadyAccepted := false
		for _, existing := range profile.Recommendations {
			if existing.Target == rec.Target && existing.Type == rec.Type && existing.Accepted {
				alreadyAccepted = true
				break
			}
		}

		if !alreadyAccepted {
			filtered = append(filtered, rec)
		}
	}

	return filtered
}

func (ps *PersonalizationService) applyCustomRules(profile *UserProfile, req *ai.AnalysisRequest) {
	for _, rule := range profile.CustomRules {
		if !rule.Enabled {
			continue
		}

		// 检查条件是否匹配
		if ps.evaluateRuleCondition(rule.Condition, req) {
			// 应用规则动作
			ps.applyRuleAction(rule.Action, req)
			rule.LastUsed = time.Now()
			// 更新规则效果（简化）
			rule.Effectiveness = math.Min(rule.Effectiveness+0.05, 1.0)
		}
	}
}

func (ps *PersonalizationService) evaluateRuleCondition(condition PersonalizationRuleCondition, req *ai.AnalysisRequest) bool {
	// 简化的条件评估
	// 实际实现需要更复杂的逻辑
	return true
}

func (ps *PersonalizationService) applyRuleAction(action RuleAction, req *ai.AnalysisRequest) {
	// 应用规则动作
	// 实际实现需要更复杂的逻辑
}

// 辅助函数
func containsInt(slice []int, item int) bool {
	for _, v := range slice {
		if v == item {
			return true
		}
	}
	return false
}

func containsString(slice []string, item string) bool {
	for _, v := range slice {
		if v == item {
			return true
		}
	}
	return false
}

// GetUserProfile 获取用户画像（JSON格式）
func (ps *PersonalizationService) GetUserProfile(userID string) (string, error) {
	ps.mu.RLock()
	defer ps.mu.RUnlock()

	profile, exists := ps.profiles[userID]
	if !exists {
		return "", fmt.Errorf("用户画像不存在")
	}

	// 转换为JSON
	data, err := json.MarshalIndent(profile, "", "  ")
	if err != nil {
		return "", fmt.Errorf("序列化画像失败: %w", err)
	}

	return string(data), nil
}

// ResetUserProfile 重置用户画像
func (ps *PersonalizationService) ResetUserProfile(userID string) error {
	ps.mu.Lock()
	defer ps.mu.Unlock()

	delete(ps.profiles, userID)
	delete(ps.feedbackDB.feedback, userID)

	log.Printf("已重置用户画像: %s", userID)
	return nil
}
