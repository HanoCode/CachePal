package services

import (
	"context"
	"time"

	"github.com/HanoCode/CachePal/internal/core/explain"
)

// applyAIExplanations enriches display-only explanations with a locally
// authorised model when aiExplain is on. It never changes risk, selection or
// paths; on any failure the rule-based text remains.
func applyAIExplanations(s *SummaryDTO, st *Settings) {
	if s == nil || st == nil || !st.AIExplain {
		return
	}
	if st.AIModel == "" {
		return
	}
	c := &explain.Client{
		Provider: st.AIProvider,
		Endpoint: st.AIEndpoint,
		Model:    st.AIModel,
		Timeout:  time.Duration(st.AITimeoutMs) * time.Millisecond,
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
		for j := range s.Sources[i].Items {
			if done >= budget || ctx.Err() != nil {
				return
			}
			item := &s.Sources[i].Items[j]
			m := explain.Meta{
				Name: item.Name, Kind: item.Kind, Risk: item.Risk,
				SizeMB: item.SizeBytes >> 20, ItemCount: item.ItemCount,
				Impact: item.Impact, AgeDays: item.LastUsedDaysAgo,
				// §2.2 结构化影响元数据同样是 metadata-only，可安全进入 AI prompt。
				RebuildCost: item.RebuildCost, RebuildCostNote: item.RebuildCostNote,
				RequiresNetwork: item.RequiresNetwork, Shared: item.Shared,
				AffectsLoginState: item.AffectsLoginState, PostCleanHint: item.PostCleanHint,
			}
			if e, ok := c.Explain(ctx, m); ok {
				item.Explanation = &e
				done++
			}
		}
	}
}
