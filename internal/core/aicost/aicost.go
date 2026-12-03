// Package aicost 把本地会话转录里的 token 用量按用户配置的模型单价折算成
// 估算花费。
//
// 只读、纯计算：不访问网络、不读取凭证、不产生删除。价格来自「模型设置」
// （用户可编辑），未配置单价的模型单独计入 Unpriced，绝不用 0 冒充已计价，
// 也不把订阅制工具的 token 折算成账单金额。
package aicost

import (
	"sort"
	"strings"
)

// Price 是一个模型每百万 token 的单价（USD）。
type Price struct {
	Input      float64
	Output     float64
	CacheRead  float64
	CacheWrite float64
}

// Tokens 是一次或一组调用的 token 用量。
type Tokens struct {
	Input      int64 `json:"input"`
	Output     int64 `json:"output"`
	CacheRead  int64 `json:"cacheRead"`
	CacheWrite int64 `json:"cacheWrite"`
}

// Total 是四类 token 之和。
func (t Tokens) Total() int64 { return t.Input + t.Output + t.CacheRead + t.CacheWrite }

// Add 把 o 累加到 t。
func (t *Tokens) Add(o Tokens) {
	t.Input += o.Input
	t.Output += o.Output
	t.CacheRead += o.CacheRead
	t.CacheWrite += o.CacheWrite
}

// Cost 按每百万 token 单价计算一次用量对应的估算花费。
// 推理 token 已含在 output 内，不重复计算。
func (p Price) Cost(t Tokens) float64 {
	return (float64(t.Input)*p.Input +
		float64(t.Output)*p.Output +
		float64(t.CacheRead)*p.CacheRead +
		float64(t.CacheWrite)*p.CacheWrite) / 1e6
}

// Normalize 把模型 id 归一化为可比较的形式：小写、去空白、去掉 [1m] 之类的
// 变体后缀。只用于价目匹配，不回写展示名。
func Normalize(model string) string {
	m := strings.ToLower(strings.TrimSpace(model))
	if i := strings.IndexByte(m, '['); i > 0 {
		m = strings.TrimSpace(m[:i])
	}
	return m
}

// Lookup 在价目表中查找模型对应的单价。
//
// 匹配顺序：精确匹配 → 最长前缀匹配。前缀匹配用于兼容带日期或版本后缀的
// 模型 id（claude-sonnet-5-20260101 命中 claude-sonnet-5），但只在至少两个
// 字符以上时生效，避免 "gpt" 这类过短键误命中。找不到时返回 false，调用方
// 必须把它计入 Unpriced，不能按 0 计价。
func Lookup(model string, prices map[string]Price) (Price, bool) {
	key := Normalize(model)
	if key == "" {
		return Price{}, false
	}
	if p, ok := prices[key]; ok {
		return p, true
	}
	best := ""
	for candidate := range prices {
		c := Normalize(candidate)
		if len(c) < 2 || c == key {
			continue
		}
		if strings.HasPrefix(key, c) && len(c) > len(best) {
			best = c
		}
	}
	if best == "" {
		return Price{}, false
	}
	return prices[best], true
}

// Table 把设置里的价目表转成以归一化 id 为键的查找表。
// 同一归一化键重复时后写入者生效（设置 UI 应避免重复，这里只保证确定性）。
func Table(prices map[string]Price) map[string]Price {
	out := make(map[string]Price, len(prices))
	keys := make([]string, 0, len(prices))
	for k := range prices {
		keys = append(keys, k)
	}
	// 排序后写入，保证重复键的结果与输入顺序无关。
	sort.Strings(keys)
	for _, k := range keys {
		out[Normalize(k)] = prices[k]
	}
	return out
}
