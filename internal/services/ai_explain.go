package services

import (
	"context"
	"time"

	"github.com/HanoCode/CachePal/internal/core/explain"
)

// statusFromResult maps the boolean ok from Explain to a status string and error msg.
func statusFromResult(ok bool, explainErr string) (aiStatus string, aiError string) {
	if !ok {
		if explainErr == "" {
			return "rule_fallback", "使用规则解释（AI 未返回结果）"
		}
		return "unknown", explainErr
	}
	return "ok", ""
}

// applyAIExplanations enriches display-only explanations with a locally
// authorised model when aiExplain is on. It never changes risk, selection or
// paths; on any failure the rule-based text remains. The AI status and error
// message are written to item.AIStatus / item.AIError for UI display.
func applyAIExplanations(s *SummaryDTO, st *Settings) {
	if s == nil || st == nil || !st.AIExplain {
		return
	}
	if st.AIModel == "" {
		return
	}
	c := &explain.Client{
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
	if c.Provider == "" {
		c.Provider = "ollama"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	budget := st.AIBatchSize
	if budget <= 0 {
		budget = 20
	}
	done := 0
	for i := range s.Sources {
		src := &s.Sources[i]
		for j := range src.Items {
			if done >= budget || ctx.Err() != nil {
				return
			}
			item := &src.Items[j]
			m := explain.AiExplainContext{
				Name: item.Name, Kind: item.Kind, Risk: item.Risk,
				Category: src.Category, SizeMB: item.SizeBytes >> 20, ItemCount: item.ItemCount,
				Impact: item.Impact, AgeDays: item.LastUsedDaysAgo,
				// §2.2 结构化影响元数据同样是 metadata-only，可安全进入 AI prompt。
				RebuildCost: item.RebuildCost, RebuildCostNote: item.RebuildCostNote,
				RequiresNetwork: item.RequiresNetwork, Shared: item.Shared,
				AffectsLoginState: item.AffectsLoginState, PostCleanHint: item.PostCleanHint,
			}
			var e explain.Explanation
			var ok bool
			e, ok = c.Explain(ctx, m)
			item.AIStatus, item.AIError = statusFromResult(ok, "")
			if ok && e != (explain.Explanation{}) {
				item.Explanation = &e
				done++
			}
		}
	}
}
