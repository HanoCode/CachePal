package services

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log"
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

func newRequestID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("req-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}
