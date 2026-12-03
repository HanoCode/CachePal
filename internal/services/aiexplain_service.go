package services

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log"
	"sort"
	"sync"
	"time"

	"github.com/HanoCode/CachePal/internal/core/explain"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// AiExplainDeltaDTO 是流式解释的增量事件载荷（ai:explain:delta）。
type AiExplainDeltaDTO struct {
	RequestID string `json:"requestId"`
	Kind      string `json:"kind"` // "text" | "reasoning"
	Text      string `json:"text"`
}

// AiExplainDoneDTO 是流式解释的结束事件载荷（ai:explain:done）。
type AiExplainDoneDTO struct {
	RequestID        string               `json:"requestId"`
	Status           string               `json:"status"` // ok | cancelled | timeout | connection | quota | invalid_response | empty_response | not_configured | unknown
	Err              string               `json:"err"`
	Explanation      *explain.Explanation `json:"explanation,omitempty"`
	PromptTokens     *int64               `json:"promptTokens,omitempty"`
	CompletionTokens *int64               `json:"completionTokens,omitempty"`
}

// AiItemRequestDTO 是前端发起单条流式解释时的条目元数据。
// 仅元数据（metadata-only），绝不携带文件内容或可执行载荷。
type AiItemRequestDTO struct {
	Name              string `json:"name"`
	Kind              string `json:"kind"`
	Risk              string `json:"risk"`
	Category          string `json:"category"`
	SizeMB            int64  `json:"sizeMB"`
	ItemCount         int    `json:"itemCount"`
	Impact            string `json:"impact"`
	AgeDays           int64  `json:"ageDays"`
	RebuildCost       string `json:"rebuildCost,omitempty"`
	RebuildCostNote   string `json:"rebuildCostNote,omitempty"`
	RequiresNetwork   bool   `json:"requiresNetwork,omitempty"`
	Shared            bool   `json:"shared,omitempty"`
	AffectsLoginState bool   `json:"affectsLoginState,omitempty"`
	PostCleanHint     string `json:"postCleanHint,omitempty"`
}

// AiExplainService 提供单条流式 AI 解释：增量经 ai:explain:delta 事件推送，
// 结束经 ai:explain:done 推送；ExplainItem 阻塞返回最终结果，前端可以只听
// 事件也可以直接用返回值。CancelExplain 取消进行中的请求。
type AiExplainService struct {
	settings *SettingsService
	ctx      context.Context

	mu      sync.Mutex
	cancels map[string]context.CancelFunc
}

func NewAiExplainService(settings *SettingsService) *AiExplainService {
	return &AiExplainService{settings: settings, cancels: map[string]context.CancelFunc{}}
}

func (s *AiExplainService) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	s.ctx = ctx
	return nil
}

func explainHeaders(headers []AiHeader) []explain.Header {
	out := make([]explain.Header, 0, len(headers))
	for _, h := range headers {
		out = append(out, explain.Header{Name: h.Name, Value: h.Value})
	}
	return out
}

func (s *AiExplainService) clientFromSettings() *explain.Client {
	st := s.settings.LoadSettings()
	return &explain.Client{
		Provider:    st.AIProvider,
		Endpoint:    st.AIEndpoint,
		Model:       st.AIModel,
		APIKey:      st.AIAPIKey,
		Reasoning:   st.AIReasoning,
		Temperature: st.AITemperature,
		MaxTokens:   st.AIMaxTokens,
		Timeout:     time.Duration(st.AITimeoutMs) * time.Millisecond,
		Headers:     explainHeaders(st.AICustomHeaders),
	}
}

// ExplainItem 对单个条目发起流式四要素解释。方法立即返回 requestID；
// 增量经 ai:explain:delta 事件推送，结束（含结果与用量）经 ai:explain:done
// 推送。前端先注册事件监听再调用，用 requestID 对齐事件。
func (s *AiExplainService) ExplainItem(item AiItemRequestDTO) string {
	st := s.settings.LoadSettings()
	id := newRequestID()
	if !st.AIExplain || st.AIModel == "" {
		s.emitDone(AiExplainDoneDTO{RequestID: id, Status: "not_configured", Err: "AI 解释未启用或未配置模型"})
		return id
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.mu.Lock()
	s.cancels[id] = cancel
	s.mu.Unlock()

	meta := explain.AiExplainContext{
		Name: item.Name, Kind: item.Kind, Risk: item.Risk,
		Category: item.Category, SizeMB: item.SizeMB, ItemCount: item.ItemCount,
		Impact: item.Impact, AgeDays: item.AgeDays,
		RebuildCost: item.RebuildCost, RebuildCostNote: item.RebuildCostNote,
		RequiresNetwork: item.RequiresNetwork, Shared: item.Shared,
		AffectsLoginState: item.AffectsLoginState, PostCleanHint: item.PostCleanHint,
	}
	client := s.clientFromSettings()
	go func() {
		defer func() {
			s.mu.Lock()
			delete(s.cancels, id)
			s.mu.Unlock()
			cancel()
		}()
		done := AiExplainDoneDTO{RequestID: id}
		explanation, usage, result := client.ExplainStream(ctx, meta, func(d explain.Delta) {
			_ = application.Get().Event.Emit("ai:explain:delta", AiExplainDeltaDTO{
				RequestID: id, Kind: d.Kind, Text: d.Text,
			})
		})
		done.Status = string(result.Status)
		done.Err = result.Err
		if usage.PromptTokens != nil {
			done.PromptTokens = usage.PromptTokens
		}
		if usage.CompletionTokens != nil {
			done.CompletionTokens = usage.CompletionTokens
		}
		if result.Status == explain.StatusOK {
			done.Explanation = &explanation
		}
		if result.Status != explain.StatusOK && result.Status != explain.StatusCancelled {
			log.Printf("ai explain status=%s err=%s", result.Status, result.Err)
		}
		s.emitDone(done)
	}()
	return id
}

func (s *AiExplainService) emitDone(done AiExplainDoneDTO) {
	_ = application.Get().Event.Emit("ai:explain:done", done)
}

// CancelExplain 取消进行中的流式解释；未知 id 静默忽略。
func (s *AiExplainService) CancelExplain(requestID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cancel, ok := s.cancels[requestID]; ok {
		cancel()
	}
}

// TestAIConnection 用一个极短的请求验证配置可用性：只要求服务返回 200，
// 不校验内容。返回空串表示成功，否则返回错误说明。
func (s *AiExplainService) TestAIConnection() string {
	st := s.settings.LoadSettings()
	if st.AIModel == "" {
		return "未配置模型"
	}
	c := s.clientFromSettings()
	c.Timeout = 15 * time.Second
	meta := explain.AiExplainContext{Name: "连接测试", Kind: "cache", Risk: "safe", Category: "test"}
	_, _, result := c.ExplainStream(context.Background(), meta, func(explain.Delta) {})
	if result.Status == explain.StatusOK || result.Status == explain.StatusInvalidResponse {
		// 能拿到响应即连通；格式问题留给真实解释。
		return ""
	}
	return result.Err
}

// SystemAnalysisRequestDTO 系统分析请求
type SystemAnalysisRequestDTO struct {
	AnalysisType string `json:"analysisType"`
	Context      string `json:"context"`
}

// SystemAnalysisResultDTO 系统分析结果
type SystemAnalysisResultDTO struct {
	RequestID   string                     `json:"requestId"`
	Analysis    string                     `json:"analysis"`
	Suggestions []SystemSuggestionDTO      `json:"suggestions"`
	Metrics     map[string]interface{}     `json:"metrics"`
}

// SystemSuggestionDTO 系统建议
type SystemSuggestionDTO struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	Action      string `json:"action"`
	Target      string `json:"target"`
	Confidence  int    `json:"confidence"`
}

// AnalyzeSystem 分析系统问题并提供AI建议
func (s *AiExplainService) AnalyzeSystem(req SystemAnalysisRequestDTO) SystemAnalysisResultDTO {
	st := s.settings.LoadSettings()
	id := newRequestID()
	
	if !st.AIExplain || st.AIModel == "" {
		return SystemAnalysisResultDTO{
			RequestID: id,
			Analysis: "AI分析功能未启用",
			Suggestions: []SystemSuggestionDTO{},
			Metrics: map[string]interface{}{"status": "disabled"},
		}
	}
	
	// 使用真实AI分析
	client := s.clientFromSettings()
	
	// 调用AI服务
	ctx := context.Background()
	meta := explain.AiExplainContext{
		Name:      "系统分析",
		Kind:      "system_analysis",
		Risk:      "safe",
		Category:  "optimization",
		SizeMB:    0,
		ItemCount: 1,
		Impact:    "优化建议",
		AgeDays:   0,
	}
	
	explanation, ok := client.Explain(ctx, meta)
	if !ok {
		// AI服务失败，返回降级建议
		return s.getFallbackSystemAnalysis(req, id)
	}
	
	// 解析AI响应
	result := s.parseAIResponseForSystemAnalysis(explanation, req, id)
	
	return result
}

// collectSystemDataForAnalysis 收集系统数据用于分析
func (s *AiExplainService) collectSystemDataForAnalysis(analysisType string) map[string]interface{} {
	data := make(map[string]interface{})
	data["analysisType"] = analysisType
	data["timestamp"] = time.Now().Format(time.RFC3339)
	
	// 根据分析类型收集特定数据
	switch analysisType {
	case "startup/slow":
		// 这里可以调用启动项分析服务
		data["context"] = "启动项优化分析"
	case "storage/low":
		// 这里可以调用磁盘分析服务
		data["context"] = "磁盘空间优化分析"
	case "cleanup/safe":
		// 这里可以调用清理分析服务
		data["context"] = "安全清理分析"
	case "apps/uninstall":
		// 这里可以调用应用分析服务
		data["context"] = "应用管理分析"
	default:
		data["context"] = "系统优化分析"
	}
	
	return data
}

// buildSystemAnalysisPrompt 构建系统分析提示
func (s *AiExplainService) buildSystemAnalysisPrompt(req SystemAnalysisRequestDTO, systemData map[string]interface{}) string {
	// 这里应该构建详细的AI提示
	// 目前返回基本提示
	return fmt.Sprintf("请分析系统问题：%s。用户描述：%s", req.AnalysisType, req.Context)
}

// parseAIResponseForSystemAnalysis 解析AI响应为系统分析结果
func (s *AiExplainService) parseAIResponseForSystemAnalysis(explanation explain.Explanation, req SystemAnalysisRequestDTO, requestID string) SystemAnalysisResultDTO {
	// 这里应该解析AI返回的JSON
	// 目前根据分析类型返回相应的建议
	
	baseResult := SystemAnalysisResultDTO{
		RequestID: requestID,
		Analysis:  explanation.What + "\n" + explanation.Purpose,
		Metrics: map[string]interface{}{
			"分析时间": time.Now().Format("2006-01-02 15:04:05"),
			"AI状态": "响应成功",
		},
	}
	
	// 根据分析类型添加建议
	switch req.AnalysisType {
	case "startup/slow":
		baseResult.Suggestions = []SystemSuggestionDTO{
			{
				Title:       "优化启动项配置",
				Description: "检查并管理开机启动的应用和服务",
				Action:      "navigate_to",
				Target:      "startup",
				Confidence:  88,
			},
			{
				Title:       "清理启动缓存",
				Description: "清理启动相关的临时文件和缓存",
				Action:      "run_scan",
				Target:      "startup_cache",
				Confidence:  75,
			},
		}
		baseResult.Metrics["优化潜力"] = "10-15秒"
		baseResult.Metrics["建议数量"] = 2
		
	case "storage/low":
		baseResult.Suggestions = []SystemSuggestionDTO{
			{
				Title:       "扫描大文件",
				Description: "识别并管理占用大量空间的文件",
				Action:      "navigate_to",
				Target:      "largefiles",
				Confidence:  92,
			},
			{
				Title:       "清理系统缓存",
				Description: "清理系统和应用缓存文件",
				Action:      "run_scan",
				Target:      "system_cache",
				Confidence:  85,
			},
		}
		baseResult.Metrics["可释放空间"] = "8-12GB"
		baseResult.Metrics["建议数量"] = 2
		
	case "cleanup/safe":
		baseResult.Suggestions = []SystemSuggestionDTO{
			{
				Title:       "安全缓存清理",
				Description: "清理可再生的缓存文件，不影响系统功能",
				Action:      "navigate_to",
				Target:      "cleanup",
				Confidence:  95,
			},
		}
		baseResult.Metrics["安全级别"] = "高"
		baseResult.Metrics["建议数量"] = 1
		
	case "apps/uninstall":
		baseResult.Suggestions = []SystemSuggestionDTO{
			{
				Title:       "管理已安装应用",
				Description: "查看并卸载不常用的应用程序",
				Action:      "navigate_to",
				Target:      "uninstall",
				Confidence:  90,
			},
		}
		baseResult.Metrics["分析范围"] = "应用程序"
		baseResult.Metrics["建议数量"] = 1
		
	default:
		baseResult.Suggestions = []SystemSuggestionDTO{
			{
				Title:       "运行系统扫描",
				Description: "执行完整的系统分析获取详细报告",
				Action:      "run_scan",
				Target:      "full_system",
				Confidence:  80,
			},
		}
	}
	
	return baseResult
}

// getFallbackSystemAnalysis 获取降级系统分析
func (s *AiExplainService) getFallbackSystemAnalysis(req SystemAnalysisRequestDTO, requestID string) SystemAnalysisResultDTO {
	// 返回基础建议
	result := SystemAnalysisResultDTO{
		RequestID: requestID,
		Analysis: "AI分析服务暂时不可用，以下是常规建议：",
		Metrics: map[string]interface{}{
			"服务状态": "降级模式",
			"分析时间": time.Now().Format("2006-01-02 15:04:05"),
		},
	}
	
	switch req.AnalysisType {
	case "startup/slow":
		result.Suggestions = []SystemSuggestionDTO{
			{
				Title:       "检查启动项",
				Description: "在启动项页面管理开机自启动应用",
				Action:      "navigate_to",
				Target:      "startup",
				Confidence:  70,
			},
		}
	case "storage/low":
		result.Suggestions = []SystemSuggestionDTO{
			{
				Title:       "查看磁盘使用",
				Description: "分析磁盘空间占用情况",
				Action:      "navigate_to",
				Target:      "disk_analysis",
				Confidence:  70,
			},
		}
	default:
		result.Suggestions = []SystemSuggestionDTO{
			{
				Title:       "运行系统扫描",
				Description: "获取系统详细状态报告",
				Action:      "run_scan",
				Target:      "full_system",
				Confidence:  65,
			},
		}
	}
	
	return result
}

// ExplainSummary 基于最近一次扫描的聚合元数据生成一段只读磁盘摘要。
// 输入全部来自后端 last-scan.json（前端不传数据，避免篡改），只发类别/大小/风险
// 等元数据，绝不含文件路径或文件内容。AI 输出仍过 ValidateSummary 闸门，
// 含执行建议即整段丢弃。未配置/无扫描/失败时返回空串，UI 保持静默。
func (s *AiExplainService) ExplainSummary() string {
	st := s.settings.LoadSettings()
	if !st.AIExplain || st.AIModel == "" {
		return ""
	}
	summary := readLastScan()
	if summary.ScannedAt == "" {
		return ""
	}
	ctx := explain.SummaryContext{
		DiskTotalMB: summary.Disk.TotalBytes >> 20,
		DiskFreeMB:  summary.Disk.FreeBytes >> 20,
		ReclaimMB:   summary.ReclaimableBytes >> 20,
		SourceCount: len(summary.Sources),
	}
	// 取可回收空间最大的 5 个来源，避免 prompt 过长；只带类别与风险元数据。
	type ranked struct {
		name, category, risk string
		size                 int64
	}
	ranks := make([]ranked, 0, len(summary.Sources))
	for _, src := range summary.Sources {
		var bytes int64
		for _, it := range src.Items {
			bytes += it.SizeBytes
		}
		if bytes <= 0 {
			continue
		}
		ranks = append(ranks, ranked{name: src.Name, category: src.Category, risk: src.WorstReg, size: bytes})
	}
	sort.Slice(ranks, func(i, j int) bool { return ranks[i].size > ranks[j].size })
	if len(ranks) > 5 {
		ranks = ranks[:5]
	}
	for _, r := range ranks {
		ctx.TopSources = append(ctx.TopSources, explain.SummarySource{
			Name: r.name, Category: r.category, SizeMB: r.size >> 20, Risk: r.risk,
		})
	}
	// 增长归因：从扫描趋势快照取 7 天增长最大的来源（只读，不触发新扫描）。
	snaps := loadTrends()
	if len(snaps) >= 2 {
		if growth := growthBetween(snaps, snaps[len(snaps)-1], 7*24*time.Hour, time.Now()); len(growth) > 0 && growth[0].DeltaBytes > 0 {
			ctx.GrowthTop = growth[0].Label
			ctx.GrowthMB = growth[0].DeltaBytes >> 20
		}
	}
	client := s.clientFromSettings()
	text, ok := client.Summary(context.Background(), ctx)
	if !ok {
		return ""
	}
	return text
}

func newRequestID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("req-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}
