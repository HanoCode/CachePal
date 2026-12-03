package services

import (
	"sort"
	"strings"
	"time"

	"github.com/HanoCode/CachePal/internal/core/aiagent"
	"github.com/HanoCode/CachePal/internal/core/aicost"
	"github.com/HanoCode/CachePal/internal/core/aimodels"
	"github.com/HanoCode/CachePal/internal/core/sessions"
)

// AIUsageService 提供「AI 用量与花费」和「已安装 AI 软件与模型」两块只读数据。
//
// 边界：
//   - 用量来自本地会话转录里可读到的 token 字段，不读取消息内容、不联网；
//   - 金额按用户在「模型设置」里维护的单价估算，未配置单价的模型单独计数，
//     绝不用 0 或均值冒充；
//   - 订阅制工具与云端调用不在本地转录里，因此估算不代表账单；
//   - 本服务不提供任何删除或修改模型的操作。
type AIUsageService struct {
	Settings *SettingsService
}

// AIUsageModelDTO 是一个模型的 token 用量与估算花费。
type AIUsageModelDTO struct {
	Model       string  `json:"model"`
	Input       int64   `json:"input"`
	Output      int64   `json:"output"`
	CacheRead   int64   `json:"cacheRead"`
	CacheWrite  int64   `json:"cacheWrite"`
	TotalTokens int64   `json:"totalTokens"`
	Priced      bool    `json:"priced"`
	Cost        float64 `json:"cost"`
}

// AIUsageAgentDTO 是一个 AI 工具（agent）的用量汇总。
type AIUsageAgentDTO struct {
	Key            string            `json:"key"`
	Name           string            `json:"name"`
	Input          int64             `json:"input"`
	Output         int64             `json:"output"`
	CacheRead      int64             `json:"cacheRead"`
	CacheWrite     int64             `json:"cacheWrite"`
	TotalTokens    int64             `json:"totalTokens"`
	EstimatedCost  float64           `json:"estimatedCost"`
	UnpricedTokens int64             `json:"unpricedTokens"`
	Models         []AIUsageModelDTO `json:"models"`
}

// AIUsageDTO 是「用量与花费」页的完整结果。
type AIUsageDTO struct {
	ScannedAt      string            `json:"scannedAt"`
	Currency       string            `json:"currency"`
	Input          int64             `json:"input"`
	Output         int64             `json:"output"`
	CacheRead      int64             `json:"cacheRead"`
	CacheWrite     int64             `json:"cacheWrite"`
	TotalTokens    int64             `json:"totalTokens"`
	EstimatedCost  float64           `json:"estimatedCost"`
	UnpricedTokens int64             `json:"unpricedTokens"`
	UnpricedModels []string          `json:"unpricedModels"`
	ObservedModels []string          `json:"observedModels"`
	Agents         []AIUsageAgentDTO `json:"agents"`
	Models         []AIUsageModelDTO `json:"models"`
	// BudgetUSD 是设置里的 30 天预算上限；0 表示未设置。
	BudgetUSD  float64 `json:"budgetUSD"`
	PeriodDays int     `json:"periodDays"`
	Note       string  `json:"note"`
}

// AIAssetToolDTO 是一个已安装的 AI 软件（agent）。
type AIAssetToolDTO struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Desc        string `json:"desc"`
	Icon        string `json:"icon"`
	Logo        string `json:"logo,omitempty"`
	HomePath    string `json:"homePath"`
	TotalBytes  int64  `json:"totalBytes"`
	TargetCount int    `json:"targetCount"`
}

// AIAssetModelDTO 是一个本地模型。
type AIAssetModelDTO struct {
	Runtime   string `json:"runtime"`
	Name      string `json:"name"`
	Path      string `json:"path"`
	SizeBytes int64  `json:"sizeBytes"`
	FileCount int    `json:"fileCount"`
	Modified  string `json:"modified,omitempty"`
}

// AIAssetsDTO 是「已安装 AI 软件与模型」页的结果。
type AIAssetsDTO struct {
	ScannedAt  string            `json:"scannedAt"`
	Tools      []AIAssetToolDTO  `json:"tools"`
	Models     []AIAssetModelDTO `json:"models"`
	ModelBytes int64             `json:"modelBytes"`
	Note       string            `json:"note"`
}

// Usage 读取本地会话转录，按 agent 与模型汇总 token 用量并折算估算花费。
// periodDays > 0 时只统计该时间窗内（按转录行时间戳）的用量；0 表示全部。
// 扫描较慢（需要逐行读取转录），由前端显式触发；结果不落盘。
func (s *AIUsageService) Usage(periodDays int) AIUsageDTO {
	now := time.Now()
	prices := s.priceTable()
	infos := sessions.Discover(homeDir())
	if periodDays < 0 {
		periodDays = 0
	}
	cutoff := ""
	if periodDays > 0 {
		cutoff = now.AddDate(0, 0, -periodDays).Format("2006-01-02")
	}

	type agg struct {
		tokens aicost.Tokens
		models map[string]aicost.Tokens
	}
	byAgent := map[string]*agg{}
	modelTotals := map[string]aicost.Tokens{}
	agentAgg := func(key string) *agg {
		a := byAgent[key]
		if a == nil {
			a = &agg{models: map[string]aicost.Tokens{}}
			byAgent[key] = a
		}
		return a
	}
	add := func(agent, model string, tokens aicost.Tokens) {
		if tokens.Total() == 0 {
			return
		}
		a := agentAgg(agent)
		cur := a.models[model]
		cur.Add(tokens)
		a.models[model] = cur
		a.tokens.Add(tokens)
		mt := modelTotals[model]
		mt.Add(tokens)
		modelTotals[model] = mt
	}
	for _, in := range infos {
		if len(in.TokensByModelDay) > 0 {
			for model, days := range in.TokensByModelDay {
				for day, tokens := range days {
					if cutoff != "" && (day == "" || day < cutoff) {
						continue
					}
					add(in.Agent, model, tokens)
				}
			}
			continue
		}
		// 转录里没有可解析时间戳时，只能在全量视图里按模型计入。
		if periodDays != 0 {
			continue
		}
		for model, tokens := range in.TokensByModel {
			add(in.Agent, model, tokens)
		}
		if len(in.TokensByModel) == 0 && in.Tokens.Total() > 0 {
			add(in.Agent, "unknown", in.Tokens)
		}
	}

	out := AIUsageDTO{
		ScannedAt:      now.Format(time.RFC3339),
		Currency:       "USD",
		Agents:         []AIUsageAgentDTO{},
		Models:         []AIUsageModelDTO{},
		UnpricedModels: []string{},
		ObservedModels: []string{},
		PeriodDays:     periodDays,
		BudgetUSD:      s.budgetUSD(),
		Note: "估算基于本地会话转录中可读到的 token 用量，按「模型设置」里的单价折算；" +
			"订阅制工具、云端调用与已被裁剪的历史不在其中，因此不等于账单。未配置单价的模型只统计 token，不计入金额。",
	}

	names := agentNames()
	unpriced := map[string]bool{}
	for key, a := range byAgent {
		dto := AIUsageAgentDTO{
			Key:    key,
			Name:   names[key],
			Models: []AIUsageModelDTO{},
		}
		if dto.Name == "" {
			dto.Name = key
		}
		modelKeys := sortedModelKeys(a.models)
		for _, model := range modelKeys {
			tokens := a.models[model]
			mdto := AIUsageModelDTO{
				Model:       model,
				Input:       tokens.Input,
				Output:      tokens.Output,
				CacheRead:   tokens.CacheRead,
				CacheWrite:  tokens.CacheWrite,
				TotalTokens: tokens.Total(),
			}
			if price, ok := aicost.Lookup(model, prices); ok {
				mdto.Priced = true
				mdto.Cost = price.Cost(tokens)
			} else {
				unpriced[model] = true
				dto.UnpricedTokens += tokens.Total()
				out.UnpricedTokens += tokens.Total()
			}
			dto.EstimatedCost += mdto.Cost
			dto.Input += tokens.Input
			dto.Output += tokens.Output
			dto.CacheRead += tokens.CacheRead
			dto.CacheWrite += tokens.CacheWrite
			dto.TotalTokens += tokens.Total()
			dto.Models = append(dto.Models, mdto)
		}
		out.EstimatedCost += dto.EstimatedCost
		out.Input += dto.Input
		out.Output += dto.Output
		out.CacheRead += dto.CacheRead
		out.CacheWrite += dto.CacheWrite
		out.TotalTokens += dto.TotalTokens
		out.Agents = append(out.Agents, dto)
	}
	sort.Slice(out.Agents, func(i, j int) bool { return out.Agents[i].TotalTokens > out.Agents[j].TotalTokens })

	for _, model := range sortedTokensKeys(modelTotals) {
		tokens := modelTotals[model]
		mdto := AIUsageModelDTO{
			Model:       model,
			Input:       tokens.Input,
			Output:      tokens.Output,
			CacheRead:   tokens.CacheRead,
			CacheWrite:  tokens.CacheWrite,
			TotalTokens: tokens.Total(),
		}
		if price, ok := aicost.Lookup(model, prices); ok {
			mdto.Priced = true
			mdto.Cost = price.Cost(tokens)
		} else {
			unpriced[model] = true
		}
		out.Models = append(out.Models, mdto)
		out.ObservedModels = append(out.ObservedModels, model)
	}
	for model := range unpriced {
		out.UnpricedModels = append(out.UnpricedModels, model)
	}
	sort.Strings(out.UnpricedModels)
	return out
}

// Assets 只读盘点已安装的 AI 软件与本地模型。
// 软件来自 aiagent 注册表的多信号检测；模型来自 aimodels 的目录盘点。
func (s *AIUsageService) Assets() AIAssetsDTO {
	now := time.Now()
	scans := aiagent.ScanAll(homeDir(), aiagent.Registry())

	out := AIAssetsDTO{
		ScannedAt: now.Format(time.RFC3339),
		Tools:     []AIAssetToolDTO{},
		Models:    []AIAssetModelDTO{},
		Note:      "只读盘点：软件按 AI 工具注册表的多信号检测，模型按本地常见目录布局统计大小。此处不提供删除或卸载。",
	}
	for _, sc := range scans {
		if !sc.Installed {
			continue
		}
		out.Tools = append(out.Tools, AIAssetToolDTO{
			Key:         sc.Key,
			Name:        sc.Name,
			Desc:        sc.Desc,
			Icon:        sc.Icon,
			Logo:        sc.Logo,
			HomePath:    sc.HomePath,
			TotalBytes:  sc.TotalBytes,
			TargetCount: len(sc.Items),
		})
	}
	sort.Slice(out.Tools, func(i, j int) bool { return out.Tools[i].TotalBytes > out.Tools[j].TotalBytes })

	for _, m := range aimodels.Discover(homeDir()) {
		out.Models = append(out.Models, AIAssetModelDTO{
			Runtime:   m.Runtime,
			Name:      m.Name,
			Path:      m.Path,
			SizeBytes: m.SizeBytes,
			FileCount: m.FileCount,
			Modified:  m.Modified,
		})
		out.ModelBytes += m.SizeBytes
	}
	return out
}

// budgetUSD 返回设置里的 30 天预算上限；未设置时为 0。
func (s *AIUsageService) budgetUSD() float64 {
	if s.Settings == nil {
		return 0
	}
	return s.Settings.LoadSettings().ModelBudgetUSD
}

// priceTable 把设置里的价目表转成归一化查找表。
func (s *AIUsageService) priceTable() map[string]aicost.Price {
	if s.Settings == nil {
		return map[string]aicost.Price{}
	}
	st := s.Settings.LoadSettings()
	prices := map[string]aicost.Price{}
	for _, p := range st.ModelPrices {
		if strings.TrimSpace(p.Model) == "" {
			continue
		}
		prices[p.Model] = aicost.Price{
			Input:      p.Input,
			Output:     p.Output,
			CacheRead:  p.CacheRead,
			CacheWrite: p.CacheWrite,
		}
	}
	return aicost.Table(prices)
}

func agentNames() map[string]string {
	out := map[string]string{}
	for _, a := range aiagent.Registry() {
		out[a.Key] = a.Name
	}
	return out
}

func sortedModelKeys(m map[string]aicost.Tokens) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func sortedTokensKeys(m map[string]aicost.Tokens) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return m[keys[i]].Total() > m[keys[j]].Total() })
	return keys
}
