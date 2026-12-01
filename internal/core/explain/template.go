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
// 不包含文件内容、代码片段或无关路径。
func (Template) Prompt(m Meta) string {
	var b strings.Builder
	b.WriteString("只输出 JSON，字段 what/purpose/risk/keepImpact，每项不超过 60 字。\n")
	b.WriteString("严格按四要素解释：what=是什么，purpose=干什么用，risk=风险，keepImpact=保留影响。\n")
	b.WriteString("只描述事实、后果与代价；禁止输出「建议清理」「建议删除」「可以删除」「应该删除」「无需保留」等执行建议，")
	b.WriteString("也不要给出清理与否的结论。\n")
	b.WriteString("不要执行命令，不要访问文件，只根据以下元数据说明：\n")
	fmt.Fprintf(&b, "名称=%s 类型=%s 风险=%s 分类=%s 大小=%dMB 文件数=%d 规则说明=%s\n",
		m.Name, m.Kind, m.Risk, m.Category, m.SizeMB, m.ItemCount, m.Impact)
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
	return b.String()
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
