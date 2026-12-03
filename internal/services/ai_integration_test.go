package services

import (
	"context"
	"testing"
	"time"

	"github.com/HanoCode/CachePal/internal/core/ai"
	"github.com/HanoCode/CachePal/internal/core/explain"
)

func TestAIIntegrationService(t *testing.T) {
	// 创建集成服务
	service := NewAIIntegrationService(nil)

	// 测试初始化
	settings := &Settings{
		AIExplain:  true,
		AIProvider: "ollama",
		AIEndpoint: "http://127.0.0.1:11434",
		AIModel:    "llama2",
	}

	err := service.Initialize(settings)
	if err != nil {
		t.Logf("初始化服务失败（可能是预期行为）: %v", err)
		// 继续测试其他功能
	}

	// 测试健康状态
	healthStatus := service.GetHealthStatus()
	t.Logf("健康状态: %v", healthStatus)

	// 测试获取使用统计
	usageStats := service.GetUsageStatistics()
	t.Logf("使用统计: %v", usageStats)
}

func TestAdapterManager(t *testing.T) {
	manager := &AdapterManager{
		adapters: make(map[ai.ProviderType]ai.Adapter),
		factory:  &ai.AdapterFactory{},
	}

	// 测试注册适配器
	config := ai.ProviderConfig{
		Type:     ai.ProviderOllama,
		Endpoint: "http://127.0.0.1:11434",
		Model:    "llama2",
		Timeout:  30 * time.Second,
	}

	adapter, err := manager.factory.NewAdapter(config)
	if err != nil {
		t.Logf("创建适配器失败（可能是预期行为）: %v", err)
		return
	}

	manager.RegisterAdapter(adapter)

	// 测试获取适配器
	_, exists := manager.GetAdapter(ai.ProviderOllama)
	if !exists {
		t.Error("无法获取已注册的适配器")
	}

	// 测试列出适配器
	adapters := manager.ListAdapters()
	if len(adapters) != 1 {
		t.Errorf("期望1个适配器，实际得到: %d", len(adapters))
	}
}

func TestAICacheService(t *testing.T) {
	cacheService := NewAICacheService()

	// 测试缓存操作
	testResult := &ai.AnalysisResult{
		ID:        "test_id",
		Timestamp: time.Now(),
		Type:      ai.AnalysisCache,
		Request:   ai.AnalysisRequest{},
		Response:  ai.AnalysisResponse{},
	}

	// 设置缓存
	err := cacheService.Set("cache_analysis", "test_key", testResult)
	if err != nil {
		t.Errorf("设置缓存失败: %v", err)
	}

	// 获取缓存
	cached, found := cacheService.Get("cache_analysis", "test_key")
	if !found {
		t.Error("无法获取缓存项")
	}
	if cached == nil {
		t.Error("获取的缓存项为空")
	}

	// 测试缓存统计
	stats := cacheService.GetStats()
	t.Logf("缓存统计: %v", stats)

	// 测试清空缓存
	cleared := cacheService.ClearCache("cache_analysis")
	if cleared != 1 {
		t.Errorf("期望清除1个缓存项，实际清除: %d", cleared)
	}
}

func TestPersonalizationService(t *testing.T) {
	ps := NewPersonalizationService()

	// 测试初始化用户画像
	preferences := ai.UserPreferences{
		Language:       "zh-CN",
		RiskTolerance:  "balanced",
		TechnicalLevel: "intermediate",
		PrivacyLevel:   "balanced",
	}

	profile, err := ps.InitializeUserProfile("test_user", preferences)
	if err != nil {
		t.Errorf("初始化用户画像失败: %v", err)
		return
	}

	if profile.UserID != "test_user" {
		t.Errorf("期望用户ID为test_user，实际得到: %s", profile.UserID)
	}

	// 测试记录分析行为
	testResult := &ai.AnalysisResult{
		ID:        "test_analysis",
		Timestamp: time.Now(),
		Type:      ai.AnalysisCache,
		Request:   ai.AnalysisRequest{},
		Response: ai.AnalysisResponse{
			Summary:    "测试分析",
			Confidence: 0.8,
		},
	}

	err = ps.RecordAnalysis("test_user", "cache_analysis", 2*time.Second, true, testResult)
	if err != nil {
		t.Errorf("记录分析行为失败: %v", err)
	}

	// 测试获取个性化分析配置
	personalizedReq, err := ps.GetPersonalizedAnalysis("test_user", "cache_analysis")
	if err != nil {
		t.Errorf("获取个性化分析配置失败: %v", err)
	}

	if personalizedReq == nil {
		t.Error("个性化分析配置为空")
	}

	// 测试生成推荐
	recommendations, err := ps.GenerateRecommendations("test_user")
	if err != nil {
		t.Errorf("生成推荐失败: %v", err)
	}

	t.Logf("生成推荐数量: %d", len(recommendations))

	// 测试获取用户画像
	profileJSON, err := ps.GetUserProfile("test_user")
	if err != nil {
		t.Errorf("获取用户画像失败: %v", err)
	}

	if profileJSON == "" {
		t.Error("用户画像JSON为空")
	}

	t.Logf("用户画像: %s", profileJSON[:min(200, len(profileJSON))])
}

func TestAIExplainIntegration(t *testing.T) {
	// 测试与现有explain包的集成
	meta := explain.Meta{
		Name:      "test cache",
		Kind:      "cache",
		SizeMB:    1,
		ItemCount: 10,
		AgeDays:   7,
	}

	// 创建简化的解释客户端
	client := &explain.Client{
		Provider: "ollama",
		Endpoint: "http://127.0.0.1:11434",
		Model:    "llama2",
		Timeout:  8 * time.Second,
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// 尝试获取解释
	explanation, ok := client.Explain(ctx, meta)
	if !ok {
		t.Logf("获取AI解释失败（可能是预期行为，如服务未运行）")

		// 测试规则回退
		ruleExplanation := explain.FromRule(meta)
		if ruleExplanation.What == "" {
			t.Error("规则解释也失败")
		}

		t.Logf("规则解释结果: %+v", ruleExplanation)
	} else {
		t.Logf("AI解释结果: %+v", explanation)
	}
}

func TestAnalysisRequestBuilding(t *testing.T) {
	// 测试分析请求构建
	reqDTO := AnalysisRequestDTO{
		Type: "cache",
		Targets: []AnalysisTargetDTO{
			{
				ID:   "target1",
				Type: "file",
				Path: "/test/path",
				Name: "测试缓存",
				Size: 1024 * 1024, // 1MB
			},
		},
		SystemInfo: &SystemInfoDTO{
			OS:           "darwin",
			TotalMemory:  16 * 1024 * 1024 * 1024,  // 16GB
			FreeMemory:   8 * 1024 * 1024 * 1024,   // 8GB
			TotalDisk:    512 * 1024 * 1024 * 1024, // 512GB
			FreeDisk:     256 * 1024 * 1024 * 1024, // 256GB
			BatteryLevel: 80,
			CPUUsage:     30.5,
		},
		Preferences: &UserPreferencesDTO{
			Language:       "zh-CN",
			RiskTolerance:  "balanced",
			TechnicalLevel: "intermediate",
			PrivacyLevel:   "balanced",
		},
		Priority: "background",
	}

	// 测试请求验证
	service := &AIAnalysisService{}
	err := service.validateRequest(reqDTO)
	if err != nil {
		t.Errorf("请求验证失败: %v", err)
	}

	// 测试缓存键生成
	cacheKey := service.generateCacheKey(reqDTO)
	if len(cacheKey) != 32 {
		t.Errorf("期望缓存键长度为32，实际得到: %d", len(cacheKey))
	}

	t.Logf("生成的缓存键: %s", cacheKey)
}

func TestPerformanceMetrics(t *testing.T) {
	metrics := &PerformanceMetrics{
		providerMetrics: make(map[string]*ProviderMetrics),
	}

	// 测试记录请求
	metrics.recordRequest(true, 2*time.Second, 1000, 0.002)
	metrics.recordRequest(false, 1*time.Second, 500, 0.001)

	// 测试记录提供商指标
	metrics.recordProviderMetrics("ollama", true, 1*time.Second, 800, 0.0016)
	metrics.recordProviderMetrics("openai", true, 500*time.Millisecond, 1200, 0.0024)

	// 验证指标
	if metrics.totalRequests != 2 {
		t.Errorf("期望总请求数为2，实际得到: %d", metrics.totalRequests)
	}

	if metrics.successful != 1 {
		t.Errorf("期望成功请求数为1，实际得到: %d", metrics.successful)
	}

	if len(metrics.providerMetrics) != 2 {
		t.Errorf("期望2个提供商指标，实际得到: %d", len(metrics.providerMetrics))
	}
}

// 辅助函数
func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
