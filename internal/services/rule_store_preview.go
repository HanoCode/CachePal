package services

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/HanoCode/CachePal/internal/core/rule"
	"github.com/HanoCode/CachePal/internal/core/safety"
	"github.com/HanoCode/CachePal/internal/core/scan"
)

// 规则包安装前的路径预览。
//
// 目的：第三方规则包在安装前能看到「它会清理哪些目录、本机现在有多大」，
// 而不是装完才发现某个包盯上了自己的工作目录。这里只做只读测量：
//   - 路径先展开 "~"，再做等价于扫描时使用的 safety 判定（policy.Check），
//     被策略拦下的路径不测量、在原路径旁标注原因；
//   - 只接受用户目录（home）下的绝对路径，与规则扫描的默认边界一致；
//   - 单次预览有总时长与总字节上限，避免恶意包声明巨大目录把界面卡死。
//
// 预览是「知情同意」的辅助手段，不能替代 safety：真正的删除仍由 clean 管线
// 逐层复核，与是否预览过无关。

const (
	// rulePackPreviewMaxPaths 是单个包最多列出的目标数。
	rulePackPreviewMaxPaths = 64
	// rulePackPreviewBudget 是预览测量的总时限；超时后剩余目标不再测量。
	rulePackPreviewBudget = 4 * time.Second
	// rulePackPreviewMaxBytes 是预览测量累计到的字节上限。
	rulePackPreviewMaxBytes = 256 << 30 // 256 GB
)

// describePackRules 汇总包内规则在本机的落点，返回规则摘要、与已有的 ID
// 冲突、无法解析或越界的路径，以及已存在目标的合计大小。
func describePackRules(reg rule.Registry) ([]RulePackRuleDTO, []string, []string, int64) {
	home := homeDir()
	policy := newPolicyFor(nil)
	existing := existingRuleIDs()
	deadline := time.Now().Add(rulePackPreviewBudget)

	out := make([]RulePackRuleDTO, 0, len(reg.Rules))
	var conflicts, unknown []string
	var total int64
	seenConflict := map[string]bool{}
	seenUnknown := map[string]bool{}
	measuredPaths := 0

	for _, r := range reg.Rules {
		dto := RulePackRuleDTO{
			ID:        r.ID,
			Name:      r.Name,
			Risk:      string(r.Risk),
			Category:  r.EffectiveCategory(),
			Platforms: r.Platforms,
			Paths:     r.Paths,
			Discover:  r.IsDiscovered(),
		}
		if existing[r.ID] && !seenConflict[r.ID] {
			seenConflict[r.ID] = true
			conflicts = append(conflicts, r.ID)
		}
		for _, p := range r.Paths {
			if measuredPaths >= rulePackPreviewMaxPaths {
				break
			}
			abs, reason := resolvePreviewPath(p, home, policy)
			if reason != "" {
				if !seenUnknown[reason] {
					seenUnknown[reason] = true
					unknown = append(unknown, reason)
				}
				continue
			}
			if _, err := os.Lstat(abs); err != nil {
				continue // 本机没有该目录：预览里不出现，属正常
			}
			dto.Targets = append(dto.Targets, abs)
			if time.Now().After(deadline) || total > rulePackPreviewMaxBytes {
				continue
			}
			size, _ := scan.MeasurePath(abs)
			dto.MeasuredBytes += size
			total += size
			measuredPaths++
		}
		out = append(out, dto)
	}
	return out, conflicts, unknown, total
}

// resolvePreviewPath 把一个规则路径展开为绝对路径并通过 safety 判定。
// 返回的第二个值非空时表示不能测量，内容是给用户看的原因。
func resolvePreviewPath(raw, home string, policy *safety.Policy) (string, string) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return "", ""
	}
	p = expandHomePath(p)
	if !filepath.IsAbs(p) {
		return "", "无法解析的路径（相对路径或含占位符）：" + raw
	}
	p = filepath.Clean(p)
	if home == "" || (p != home && !strings.HasPrefix(p, home+string(filepath.Separator))) {
		return "", "不在用户目录下： " + raw
	}
	if policy != nil {
		if err := policy.Check(p); err != nil {
			return "", "受保护，安装后也不会被清理： " + raw
		}
	}
	return p, ""
}

// existingRuleIDs 返回当前生效注册表里已存在的规则 ID（内置 + 已启用包 +
// 自定义规则 + 内置编辑覆盖），用于提示「会与已有规则同 ID」。
func existingRuleIDs() map[string]bool {
	out := map[string]bool{}
	if reg, err := rule.LoadBuiltin(); err == nil {
		for _, r := range reg.Rules {
			out[r.ID] = true
		}
	}
	if reg, _ := enabledPackRegistry(); reg != nil {
		for _, r := range reg.Rules {
			out[r.ID] = true
		}
	}
	return out
}
