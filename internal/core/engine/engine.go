// Package engine 组装一次性的 core 引擎（规则 + 策略 + 执行器 + 进程否决器）。
//
// CLI、MCP server 等无头入口共用同一份装配逻辑，保证「界面之外的调用方」
// 走的是和 GUI 完全相同的闸门链，而不是各自拼一套更宽松的删除通道。
package engine

import (
	"fmt"
	"os"

	"github.com/HanoCode/CachePal/internal/core/clean"
	"github.com/HanoCode/CachePal/internal/core/guard"
	"github.com/HanoCode/CachePal/internal/core/rule"
	"github.com/HanoCode/CachePal/internal/core/safety"
	"github.com/HanoCode/CachePal/internal/core/trash"
)

// Engine 是无头调用方需要的最小依赖集合。字段导出，便于上层按需取用。
type Engine struct {
	Reg      *rule.Registry
	Policy   *safety.Policy
	Executor clean.Executor
	Guard    *guard.Guard
	// Home 是本次装配认定的用户主目录（策略以此为边界）。
	Home string
}

// New 用内置规则装配引擎。home 为空时取当前用户主目录。
func New(home string) (*Engine, error) {
	reg, err := rule.LoadBuiltin()
	if err != nil {
		return nil, fmt.Errorf("加载内置规则: %w", err)
	}
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	policy := safety.NewPolicy(home, reg.Protected, nil, nil, false)
	g := guard.New(guard.Config{})
	return &Engine{
		Reg:      reg,
		Policy:   policy,
		Executor: clean.NewLocalWithVetoer(policy, trash.New(), g),
		Guard:    g,
		Home:     home,
	}, nil
}
