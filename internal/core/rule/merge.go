package rule

import "fmt"

// MergeWarning 描述一条在合并时被安全规则拒绝或降级的改动。
// 调用方（GUI 扫描的错误事件 / CLI 的 warning 字段）原样展示给用户。
type MergeWarning struct {
	RuleID string
	Msg    string
}

func (w MergeWarning) Error() string { return w.Msg }

// MergeOptions 控制一次跨来源合并的行为。
type MergeOptions struct {
	// AllowOverride 允许同 ID 的自定义规则或规则包替换内置规则。
	// 即使为 true，风险等级也只能「更保守」，不能降级（见 MergeInto）。
	AllowOverride bool
}

// MergeInto 把 src 合并进 dst，并返回被安全规则拒绝的降级尝试。
//
// 安全不变量（不论 AllowOverride 取值）：
//  1. 同 ID 覆盖时，src 规则的风险等级不得低于 dst 现有规则。试图降级
//     （例如 sensitive → safe）的条目整条丢弃，并记入 warnings。
//  2. 同 ID 覆盖时，若 dst 现有规则不可按路径删除（NoPathDelete），src 也
//     必须声明同样的约束；否则攻击者可以用一条「同名但普通」的规则替换掉
//     系统级保护项。
//  3. 不允许通过覆盖把规则从「不可选」变成「可选」：风险等级秩单调已经
//     覆盖了 protected/unknown，这里额外保证 risk 字段本身不被清空。
//
// 这三条让「风险语义只存在于 core」在数据层成立：即使规则目录被写入
// 恶意 TOML、或远程规则包被投毒，删除闸门看到的仍是内置的保守等级。
func MergeInto(dst *Registry, src *Registry, opts MergeOptions) []MergeWarning {
	if dst == nil || src == nil {
		return nil
	}
	var warnings []MergeWarning
	pos := make(map[string]int, len(dst.Rules))
	for i, r := range dst.Rules {
		pos[r.ID] = i
	}
	for _, incoming := range src.Rules {
		if i, ok := pos[incoming.ID]; ok {
			existing := dst.Rules[i]
			if !opts.AllowOverride {
				continue
			}
			if incoming.Risk == "" || incoming.Risk.weakerThan(existing.Risk) {
				warnings = append(warnings, MergeWarning{
					RuleID: incoming.ID,
					Msg: fmt.Sprintf("规则 %s 试图把风险从 %q 降级为 %q，已忽略该覆盖",
						incoming.ID, existing.Risk, incoming.Risk),
				})
				continue
			}
			if existing.NoPathDelete && !incoming.NoPathDelete {
				warnings = append(warnings, MergeWarning{
					RuleID: incoming.ID,
					Msg:    fmt.Sprintf("规则 %s 试图取消系统级禁删约束，已忽略该覆盖", incoming.ID),
				})
				continue
			}
			dst.Rules[i] = incoming
			continue
		}
		pos[incoming.ID] = len(dst.Rules)
		dst.Rules = append(dst.Rules, incoming)
	}
	dst.Protected = append(dst.Protected, src.Protected...)
	dst.ProtectedPaths = append(dst.ProtectedPaths, src.ProtectedPaths...)
	return warnings
}
