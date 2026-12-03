// Package services 的 WorkbenchService 为 GUI 提供三块只读/受控数据：
// MCP 接入配置、项目维度缓存报告与清理、空间归因账本。
//
// 它只做参数校验与组合，不重写任何安全规则：项目清理调用 core/projects.Purge，
// 后者再走 clean.Executor 的 policy → risk → veto → identity → trash 闸门。
package services

import (
	"context"
	"os"
	"time"

	"github.com/HanoCode/CachePal/internal/core/attribution"
	coreengine "github.com/HanoCode/CachePal/internal/core/engine"
	"github.com/HanoCode/CachePal/internal/core/projects"
	"github.com/HanoCode/CachePal/internal/core/scan"
	"github.com/HanoCode/CachePal/internal/core/space"
	"github.com/HanoCode/CachePal/internal/mcp"
)

const workbenchTimeout = 10 * time.Minute

// WorkbenchService 是 GUI 侧「AI 接入 / 项目页 / 归因卡片」的后端。
type WorkbenchService struct {
	ctx           context.Context
	eng           *coreengine.Engine
	CustomCleanup *CustomCleanupService
}

// NewWorkbenchService 装配引擎；失败时保留 nil，调用方返回明确错误。
func NewWorkbenchService() *WorkbenchService {
	e, err := coreengine.New("")
	if err != nil {
		return &WorkbenchService{}
	}
	return &WorkbenchService{eng: e}
}

// MCPSetupDTO 是设置页「AI 接入」面板展示的接入信息。
type MCPSetupDTO struct {
	Command string   `json:"command"`
	Args    []string `json:"args"`
	// ClaudeJSON / CursorJSON 可直接给 `claude mcp add-json` 或写进 MCP 配置。
	ClaudeJSON string `json:"claudeJson"`
	CursorJSON string `json:"cursorJson"`
	CodexTOML  string `json:"codexToml"`
	// Available 表示可执行文件存在（GUI 主二进制已支持 mcp 子命令）。
	Available bool   `json:"available"`
	ToolCount int    `json:"toolCount"`
	Note      string `json:"note"`
	// DeleteEnabled 表示用户已授权 MCP 删除（cachepal_clean 是否可用）。
	DeleteEnabled bool `json:"deleteEnabled"`
	// DeleteStatus 是授权状态说明，未授权时说明如何开启。
	DeleteStatus string `json:"deleteStatus"`
}

// MCPSetup 返回当前可执行文件的接入配置。只返回文本，不写用户配置文件。
//
// 删除权限默认关闭：MCP server 只认 GUI 写出的授权文件（见 internal/mcp/auth.go），
// 因此这里把授权状态与「怎么开」一并返回，配置片段是否携带会话 nonce 也由此决定。
func (s *WorkbenchService) MCPSetup() MCPSetupDTO {
	exe, err := os.Executable()
	if err != nil || exe == "" {
		exe = "cachepal"
	}
	status := mcp.GrantStatus()
	dto := MCPSetupDTO{
		Command:       exe,
		Args:          []string{"mcp"},
		ClaudeJSON:    mcp.ClientConfig("claude", exe, status.Nonce),
		CursorJSON:    mcp.ClientConfig("cursor", exe, status.Nonce),
		CodexTOML:     mcp.ClientConfig("codex", exe, status.Nonce),
		Available:     err == nil,
		ToolCount:     mcp.ToolCount(),
		DeleteEnabled: status.Enabled,
	}
	if status.Enabled {
		dto.DeleteStatus = "已授权：agent 可以清理非敏感缓存，敏感与模型项仍需你在界面中确认。"
	} else {
		dto.DeleteStatus = status.Reason + "；未授权时 agent 只能扫描和生成计划。"
	}
	if err != nil {
		dto.Note = "无法定位可执行文件，请把 command 改成 cachepal 的实际路径。"
	} else {
		dto.Note = "复制配置后重启客户端。所有删除仍进系统回收站，且需要先生成计划。"
	}
	return dto
}

// EnableMCPDelete 让用户在 GUI 中显式开启 MCP 删除权限。
// 这是 agent 唯一无法自行获得的凭据：只有 GUI 进程能写授权文件。
func (s *WorkbenchService) EnableMCPDelete(ruleAllowlist []string, maxBytesMB int64, ttlHours int) MCPSetupDTO {
	_, _ = mcp.EnableGrant(mcp.GrantOptions{
		RuleAllowlist: ruleAllowlist,
		MaxBytes:      maxBytesMB << 20,
		TTLHours:      ttlHours,
	})
	return s.MCPSetup()
}

// DisableMCPDelete 撤销 MCP 删除权限；之后所有 cachepal_clean 调用都会被拒绝。
func (s *WorkbenchService) DisableMCPDelete() MCPSetupDTO {
	_ = mcp.DisableGrant()
	return s.MCPSetup()
}

// ProjectsReport 按项目汇总构建缓存并附 git 状态。
func (s *WorkbenchService) ProjectsReport(roots []string, minMB int) *projects.Report {
	if s.eng == nil {
		return &projects.Report{Note: "引擎未初始化"}
	}
	ctx, cancel := context.WithTimeout(s.ctxOrBackground(), workbenchTimeout)
	defer cancel()
	return projects.Discover(ctx, s.eng.Reg, roots, minMB)
}

// PurgeProjects 清理项目缓存。confirm=false 时只做 dry-run。
func (s *WorkbenchService) PurgeProjects(roots, only []string, includeReview, confirm bool) *projects.PurgeOutcome {
	if s.eng == nil {
		return &projects.PurgeOutcome{Note: "引擎未初始化"}
	}
	ctx, cancel := context.WithTimeout(s.ctxOrBackground(), workbenchTimeout)
	defer cancel()
	rep := projects.Discover(ctx, s.eng.Reg, roots, 0)
	want := map[string]bool{}
	for _, p := range only {
		want[p] = true
	}
	return projects.Purge(ctx, s.eng.Reg, s.eng.Executor, rep, want, includeReview, !confirm)
}

// AttributionReport 计算卷容量与已归因/未归因的账本。
func (s *WorkbenchService) AttributionReport() *attribution.Report {
	if s.eng == nil {
		return &attribution.Report{Note: "引擎未初始化"}
	}
	ctx, cancel := context.WithTimeout(s.ctxOrBackground(), workbenchTimeout)
	defer cancel()
	plan, err := scan.New(s.eng.Reg, s.eng.Policy, s.eng.Home).Scan(ctx)
	if err != nil {
		return &attribution.Report{Note: "扫描失败: " + err.Error()}
	}
	vol, ok := space.Read(s.eng.Home)
	return attribution.Build(vol, ok, plan.Candidates)
}

func (s *WorkbenchService) ctxOrBackground() context.Context {
	if s.ctx == nil {
		return context.Background()
	}
	return s.ctx
}
