// Package policy 在 safety 与 rule 闸门之上提供能力（Capability）门控。
//
// 它只做包装：安全判定仍由 safety 包完成，风险语义仍由 rule.Risk 决定，
// 本包不重复实现这些判定，也不改变 scan 端的默认勾选行为。
package policy

import (
	"context"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/HanoCode/CachePal/internal/core/refcheck"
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

// Budget 限制一次运行可授权的总量。0 表示该维度不限制。
// 它是纵深防御的第四道闸门：即使候选通过了风险与安全判定，
// 超预算的项仍被跳过，避免单次清理规模失控。
type Budget struct {
	MaxItems     int
	MaxBytes     int64
	MaxSensitive int
}

// Authorizer 持有一次运行的能力集合、安全策略与预算记账。
// 每次运行应构造一个新的 Authorizer；预算计数并发安全。
type Authorizer struct {
	safety  *safety.Policy
	granted map[Capability]bool
	budget  Budget
	// ref is optional. When set, a Consumer hit blocks deletion of that item.
	ref *refcheck.Checker

	mu            sync.Mutex
	usedItems     int
	usedBytes     int64
	usedSensitive int
}

// New 构造 Authorizer（无预算限制）。granted 会被复制，调用方之后修改不影响它。
// sp 为 nil 时跳过路径级安全检查（仅用于测试，生产路径必须传入）。
func New(sp *safety.Policy, granted map[Capability]bool) *Authorizer {
	return NewWithBudget(sp, granted, Budget{})
}

// NewWithBudget 构造带预算记账的 Authorizer。
func NewWithBudget(sp *safety.Policy, granted map[Capability]bool, budget Budget) *Authorizer {
	g := make(map[Capability]bool, len(granted))
	for k, v := range granted {
		g[k] = v
	}
	return &Authorizer{safety: sp, granted: g, budget: budget}
}

// WithRefChecker enables reference checking on this Authorizer. Call it
// before AuthorizeAll (i.e. before any concurrent use); it returns the same
// instance for chaining.
func (a *Authorizer) WithRefChecker(c *refcheck.Checker) *Authorizer {
	a.ref = c
	return a
}

// checkBudget 在通过所有闸门后记账。超限时返回原因且不记账。
func (a *Authorizer) checkBudget(c scan.Candidate) string {
	a.mu.Lock()
	defer a.mu.Unlock()

	if a.budget.MaxItems > 0 && a.usedItems >= a.budget.MaxItems {
		return "本次运行预算已满：项数"
	}
	if a.budget.MaxBytes > 0 && a.usedBytes+c.SizeBytes > a.budget.MaxBytes {
		return "本次运行预算已满：体积"
	}
	if a.budget.MaxSensitive > 0 && c.Risk == rule.RiskSensitive && a.usedSensitive >= a.budget.MaxSensitive {
		return "本次运行预算已满：敏感项数"
	}

	a.usedItems++
	a.usedBytes += c.SizeBytes
	if c.Risk == rule.RiskSensitive {
		a.usedSensitive++
	}
	return ""
}

// Granted 报告是否授予了某项能力。
func (a *Authorizer) Granted(c Capability) bool {
	return a.granted[c]
}

// AuthorizeAll 对每个候选做授权判定，返回可删除项与被跳过项（含原因）。
// allowSensitive 为 true 时放行 RiskSensitive（用户已显式确认或策略预授权）；
// 为 false 时 sensitive 一律跳过。
//
// 判定顺序：
//  1. 风险闸门：不可选风险（protected / unknown）直接跳过。
//     2a. measure_only 门控：未二次确认（ConfirmedMeasureOnly）直接跳过。
//     2b. 敏感门控：RiskSensitive 仅在 allowSensitive 为 true 时放行。
//  3. 路径安全：safety.CheckAll（deny-list、符号链接等）。
//  4. 文件级安全：safety.Judge 的 VerdictDenied（受保护文件名/扩展名）。
//  5. 预算记账：超过 Budget 的项被跳过，原因写入 Skip。
//
// 注意：VerdictNeedsReview（最近 24h 修改）在此不作拒绝。勾选状态由 scanner
// 在扫描阶段降级为 false（Candidate.NeedsReview），此处不重复处理。
func (a *Authorizer) AuthorizeAll(cands []scan.Candidate, allowSensitive bool) (deletable []scan.Candidate, skipped []Skip) {
	for _, c := range cands {
		if reason := a.check(c, allowSensitive); reason != "" {
			skipped = append(skipped, Skip{RuleID: c.RuleID, Reason: reason})
			continue
		}
		if reason := a.checkBudget(c); reason != "" {
			skipped = append(skipped, Skip{RuleID: c.RuleID, Reason: reason})
			continue
		}
		deletable = append(deletable, c)
	}
	return deletable, skipped
}

// check 返回拒绝原因；空字符串表示允许。
func (a *Authorizer) check(c scan.Candidate, allowSensitive bool) string {
	if !c.Selectable() {
		return fmt.Sprintf("风险 %q 不可清理", c.Risk)
	}

	// 系统级禁删位置（WinSxS / 特权包存储）：即使二次确认也拒绝路径删除，
	// 只引导官方命令（DESIGN.md §10.5）。
	if c.NoPathDelete {
		return "系统级位置禁止按路径删除，请执行官方命令"
	}

	if c.Risk.NeedsSecondConfirm() && !c.ConfirmedMeasureOnly {
		return "模型/共享缓存需二次确认后才能清理"
	}

	if c.Risk == rule.RiskSensitive && !allowSensitive {
		return "sensitive 项需显式确认"
	}

	if a.safety == nil {
		return ""
	}
	if err := a.safety.CheckAll(c.Paths); err != nil {
		return err.Error()
	}
	for _, p := range c.ExecutionPaths() {
		if err := a.safety.Check(p); err != nil {
			return err.Error()
		}
		if v, reason := a.safety.Judge(p, modTime(p)); v == safety.VerdictDenied {
			return reason
		}
	}
	// 引用检查：Consumer 表示项目代码/配置正在引用该路径，拒绝清理；
	// Historical / None / Unknown 不拒绝（Unknown 仅表示预算内未查完）。
	if a.ref != nil {
		r := a.ref.Check(context.Background(), c.Kind, c.Paths)
		if r.Verdict == refcheck.Consumer {
			where := ""
			if len(r.Evidence) > 0 {
				where = fmt.Sprintf("（%s:%d）", r.Evidence[0].File, r.Evidence[0].Line)
			}
			return fmt.Sprintf("被项目代码/配置引用%s，拒绝清理", where)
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
