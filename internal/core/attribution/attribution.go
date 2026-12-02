// Package attribution 把「磁盘用了多少」和「CachePal 解释了多少」对上账。
//
// 它回答的是评审里那个最难回答的问题：磁盘用了 480G，CachePal 只列出 120G，
// 剩下 360G 在哪？答案是：在未归因里。承认这一点比假装覆盖全盘更有用——
// 用户能立刻看出「清理工具不是磁盘占用的全部解释」，也就不会在清完 20G
// 之后觉得工具没用。
package attribution

import (
	"fmt"

	"github.com/HanoCode/CachePal/internal/core/rule"
	"github.com/HanoCode/CachePal/internal/core/scan"
	"github.com/HanoCode/CachePal/internal/core/space"
)

// Segment 是账本里的一段。
type Segment struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Bytes int64  `json:"bytes"`
}

// Report 是一次归因结果。
type Report struct {
	Volume      space.Usage `json:"volume"`
	VolumeKnown bool        `json:"volumeKnown"`
	// Attributed 是所有被规则命中的字节（含不可清理项）。
	Attributed int64 `json:"attributedBytes"`
	// Reclaimable 是可勾选（selectable）的部分，即「现在就能清」的上限。
	Reclaimable int64 `json:"reclaimableBytes"`
	// Locked 是被风险模型锁住的部分（protected / unknown / measure_only）。
	Locked int64 `json:"lockedBytes"`
	// Unattributed = 已用 - 已归因。可能是负值（扫描期间文件变化），下限归零。
	Unattributed int64            `json:"unattributedBytes"`
	ByRisk       map[string]int64 `json:"byRisk"`
	ByCategory   map[string]int64 `json:"byCategory"`
	Segments     []Segment        `json:"segments"`
	// Coverage 是已归因占已用的比例（0-1）；卷未知时为 0。
	Coverage float64 `json:"coverage"`
	Note     string  `json:"note,omitempty"`
}

// Build 用一次扫描的候选与卷容量算出账本。volOK=false 时只报已归因部分。
func Build(vol space.Usage, volOK bool, cands []scan.Candidate) *Report {
	r := &Report{
		Volume:      vol,
		VolumeKnown: volOK,
		ByRisk:      map[string]int64{},
		ByCategory:  map[string]int64{},
	}
	for _, c := range cands {
		r.Attributed += c.SizeBytes
		r.ByRisk[string(c.Risk)] += c.SizeBytes
		cat := c.Category
		if cat == "" {
			cat = "other"
		}
		r.ByCategory[cat] += c.SizeBytes
		if c.Selectable() && c.Risk != rule.RiskMeasureOnly {
			r.Reclaimable += c.SizeBytes
		} else {
			// measure_only 虽然「可选」，但删除需要二次确认（模型权重、共享 blob），
			// 归到受保护侧更接近用户的实际可行动范围。
			r.Locked += c.SizeBytes
		}
	}

	if volOK && vol.Used > 0 {
		r.Unattributed = vol.Used - r.Attributed
		if r.Unattributed < 0 {
			// 扫描期间有文件被删/被系统回收，或候选跨了多个卷。
			r.Unattributed = 0
		}
		r.Coverage = float64(r.Attributed) / float64(vol.Used)
		if r.Coverage > 1 {
			r.Coverage = 1
		}
		r.Segments = []Segment{
			{Key: "reclaimable", Label: "可清理", Bytes: r.Reclaimable},
			{Key: "locked", Label: "受保护/仅测量", Bytes: r.Locked},
			{Key: "unattributed", Label: "未归因", Bytes: r.Unattributed},
		}
	} else {
		r.Segments = []Segment{
			{Key: "reclaimable", Label: "可清理", Bytes: r.Reclaimable},
			{Key: "locked", Label: "受保护/仅测量", Bytes: r.Locked},
		}
		r.Note = "volume usage is unavailable on this platform; only attributed bytes are reported"
	}

	if volOK && r.Coverage < 0.05 && vol.Used > 10<<30 {
		r.Note = fmt.Sprintf("CachePal explains only %.1f%% of used space; the rest is OS, apps, media and documents, not cache",
			r.Coverage*100)
	}
	// 段顺序固定为「可清理 → 受保护 → 未归因」：这是用户阅读的顺序，
	// 按大小排序会让「未归因」永远排第一，反而掩盖了可行动的部分。
	return r
}
