package explain

import (
	"fmt"
	"strings"
)

// Field 是四要素模板中的固定字段。字段顺序即 UI 与 prompt 的统一口径。
type Field struct {
	Key   string
	Label string
}

// Template 是解释文案的唯一口径：四要素固定、只描述事实与后果、禁止执行建议。
// rule-based 文案由人工审核的规则库生成，天然符合该口径；AI 输出必须过 Validate 闸门。
type Template struct{}

// FourPart 是默认（也是唯一）的四要素模板。
var FourPart = Template{}

// Fields 返回固定顺序的四要素字段。
func (Template) Fields() []Field {
	return []Field{
		{Key: "what", Label: "是什么"},
		{Key: "purpose", Label: "干什么用"},
		{Key: "risk", Label: "风险"},
		{Key: "keepImpact", Label: "保留影响"},
	}
}

// Prompt 生成 metadata-only 提示词。结构化影响元数据只以文字描述加入，
// 不包含文件内容、代码片段或无关路径。输出受 FourPart.Validate() 闸门约束。
func (Template) Prompt(m AiExplainContext) string {
	var b strings.Builder
	b.WriteString("只输出 JSON，字段 what/purpose/risk/keepImpact，每项不超过 60 字。\n")
	b.WriteString("严格按四要素解释：what=是什么，purpose=干什么用，risk=风险，keepImpact=保留影响。\n")
	b.WriteString("只描述事实、后果与代价；禁止输出「建议清理」「建议删除」「可以删除」「应该删除」「无需保留」等执行建议，")
	b.WriteString("也不要给出清理与否的结论。\n")
	b.WriteString("不要执行命令，不要访问文件，只根据以下元数据说明：\n")
	fmt.Fprintf(&b, "名称=%s 类型=%s 风险=%s 分类=%s 大小=%dMB 文件数=%d 规则说明=%s\n",
		m.Name, m.Kind, m.Risk, m.Category, m.SizeMB, m.ItemCount, m.Impact)
	if m.AgeDays >= 0 {
		fmt.Fprintf(&b, "距上次使用=%d天\n", m.AgeDays)
	}
	if m.RebuildCost != "" {
		fmt.Fprintf(&b, "重建代价=%s\n", m.RebuildCost)
	}
	if m.RebuildCostNote != "" {
		fmt.Fprintf(&b, "重建代价说明=%s\n", m.RebuildCostNote)
	}
	if m.RequiresNetwork {
		b.WriteString("重建需要联网\n")
	}
	if m.Shared {
		b.WriteString("与其他工具共享，实际释放空间可能小于显示值\n")
	}
	if m.AffectsLoginState {
		b.WriteString("可能影响登录态\n")
	}
	if m.PostCleanHint != "" {
		fmt.Fprintf(&b, "清理后提示=%s\n", m.PostCleanHint)
	}
	// 状态感知指导：风险/类型决定解释重心，避免模型泛泛而谈。
	b.WriteString(stateGuidance(m))
	b.WriteString("\n若信息不足，必须明确说明不确定性，不得编造用途、所有权、备份或恢复保证。")
	return b.String()
}

// stateGuidance returns state-specific prompt guidance. The risk/kind comes
// from core scan results; the model must not override or reinterpret them.
func stateGuidance(m AiExplainContext) string {
	var g strings.Builder
	switch m.Risk {
	case "protected", "unknown":
		g.WriteString("\n当前状态：该项不可选中清理。必须在 risk/keepImpact 中明确说明不可清理原因，不得暗示可删除或提供绕过方式。")
	case "sensitive":
		g.WriteString("\n当前状态：敏感数据，默认不勾选。说明删除后的具体影响（如会话丢失、需重新登录/下载）；不要给清理结论。")
	case "regret":
		g.WriteString("\n当前状态：可重建但可能带来不便。说明重建成本与代价，不要给清理结论。")
	case "confirm", "destructive":
		g.WriteString("\n当前状态：删除后果较重或不可逆。必须明确不可恢复/高代价后果，不要淡化风险。")
	case "safe":
		g.WriteString("\n当前状态：可自动再生缓存。说明再生方式与可能的短暂影响，不要夸大风险。")
	case "measure_only":
		g.WriteString("\n当前状态：仅计量/需二次确认。说明其用途与清理的实际影响，不要把它当普通缓存。")
	}
	switch m.Kind {
	case "model":
		g.WriteString(" 若为模型权重，说明重新下载的体积/时间成本。")
	case "session":
		g.WriteString(" 若为会话/历史数据，说明丢失的是上下文而非程序本体。")
	case "log":
		g.WriteString(" 若为日志，说明通常用于诊断，删除后无法回溯。")
	}
	if m.Shared {
		g.WriteString(" 共享数据：实际释放空间可能小于显示值。")
	}
	if m.AffectsLoginState {
		g.WriteString(" 可能影响登录态：删除后可能需要重新登录。")
	}
	return g.String()
}

// executionAdvicePhrases 是 AI 解释中不得出现的执行建议措辞。
// 命中任一项即整条丢弃并回退 rule-based 文案，避免模型绕过「AI 只解释」裁决。
var executionAdvicePhrases = []string{
	"建议清理", "建议删除", "推荐清理", "推荐删除", "可以删除",
	"应该删除", "应当清理", "应立即删除", "尽快清理", "无需保留",
	"可以安全删除", "建议清空", "应该清理",
}

// Validate 判断 AI 输出是否仍是纯解释：必填要素齐全且不含执行建议。
func (Template) Validate(e Explanation) bool {
	if e.What == "" || e.Purpose == "" {
		return false
	}
	for _, text := range []string{e.What, e.Purpose, e.Risk, e.KeepImpact} {
		for _, phrase := range executionAdvicePhrases {
			if strings.Contains(text, phrase) {
				return false
			}
		}
	}
	return true
}
