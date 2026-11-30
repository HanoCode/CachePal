// Package policy 在 safety 与 rule 闸门之上提供能力（Capability）门控。
//
// 它只做包装：安全判定仍由 safety 包完成，风险语义仍由 rule.Risk 决定，
// 本包不重复实现这些判定，也不改变 scan 端的默认勾选行为。
package policy

import (
	"fmt"
	"os"
	"time"

	"github.com/HanoCode/CachePal/internal/core/rule"
	"github.com/HanoCode/CachePal/internal/core/safety"
	"github.com/HanoCode/CachePal/internal/core/scan"
)

// Capability 表示 host 启动时授予的一项能力。
type Capability string

const (
	// CapDeleteSensitive 允许清理 RiskSensitive 候选（会话历史、本地模型、VM 镜像等）。
	// 即使授予，每次运行仍需 requireSensitiveConfirm 显式确认。
	CapDeleteSensitive Capability = "delete_sensitive"
)

// Skip 记录一个被拒绝的候选及原因。
type Skip struct {
	RuleID string
	Reason string
}

// Authorizer 持有一次运行的能力集合与安全策略。
// 每次运行应构造一个新的 Authorizer；它不持有可变状态，并发安全。
type Authorizer struct {
	safety  *safety.Policy
	granted map[Capability]bool
}

// New 构造 Authorizer。granted 会被复制，调用方之后修改不影响它。
// sp 为 nil 时跳过路径级安全检查（仅用于测试，生产路径必须传入）。
func New(sp *safety.Policy, granted map[Capability]bool) *Authorizer {
	g := make(map[Capability]bool, len(granted))
	for k, v := range granted {
		g[k] = v
	}
	return &Authorizer{safety: sp, granted: g}
}

// Granted 报告是否授予了某项能力。
func (a *Authorizer) Granted(c Capability) bool {
	return a.granted[c]
}

// AuthorizeAll 对每个候选做授权判定，返回可删除项与被跳过项（含原因）。
//
// 判定顺序：
//  1. 风险闸门：不可选风险（protected / unknown / measure_only）直接跳过。
//  2. 能力门控：RiskSensitive 需要 requireSensitiveConfirm 为 true 且已授予
//     CapDeleteSensitive，否则整体跳过。
//  3. 路径安全：safety.CheckAll（deny-list、符号链接等）。
//  4. 文件级安全：safety.Judge 的 VerdictDenied（受保护文件名/扩展名）。
//
// 注意：VerdictNeedsReview（最近 24h 修改）在此不作拒绝，也不影响勾选，
// 保持与现有行为一致。该问题记录在 todo 中单独处理。
func (a *Authorizer) AuthorizeAll(cands []scan.Candidate, requireSensitiveConfirm bool) (deletable []scan.Candidate, skipped []Skip) {
	for _, c := range cands {
		if reason := a.check(c, requireSensitiveConfirm); reason != "" {
			skipped = append(skipped, Skip{RuleID: c.RuleID, Reason: reason})
			continue
		}
		deletable = append(deletable, c)
	}
	return deletable, skipped
}

// check 返回拒绝原因；空字符串表示允许。
func (a *Authorizer) check(c scan.Candidate, requireSensitiveConfirm bool) string {
	if !c.Selectable() {
		return fmt.Sprintf("风险 %q 不可清理", c.Risk)
	}

	if c.Risk == rule.RiskSensitive {
		if !requireSensitiveConfirm {
			return "sensitive 项需显式确认"
		}
		if !a.granted[CapDeleteSensitive] {
			return "未授予 delete_sensitive 能力"
		}
	}

	if a.safety == nil {
		return ""
	}
	if err := a.safety.CheckAll(c.Paths); err != nil {
		return err.Error()
	}
	for _, p := range c.Paths {
		if v, reason := a.safety.Judge(p, modTime(p)); v == safety.VerdictDenied {
			return reason
		}
	}
	return ""
}

// modTime 读取路径修改时间；失败时返回零值（Judge 会跳过 recency 判定）。
func modTime(p string) time.Time {
	fi, err := os.Stat(p)
	if err != nil {
		return time.Time{}
	}
	return fi.ModTime()
}
