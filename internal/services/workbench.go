// Package services 的 WorkbenchService 为 GUI 提供三块只读/受控数据：
// MCP 接入配置、项目维度缓存报告与清理、空间归因账本。
//
// 它只做参数校验与组合，不重写任何安全规则：项目清理调用 core/projects.Purge，
// 后者再走 clean.Executor 的 policy → risk → veto → identity → trash 闸门。
package services

import (
	"context"
	"encoding/json"
	"fmt"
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
}

// MCPSetup 返回当前可执行文件的接入配置。只返回文本，不写用户配置文件。
func (s *WorkbenchService) MCPSetup() MCPSetupDTO {
	exe, err := os.Executable()
	if err != nil || exe == "" {
		exe = "cachepal"
	}
	snippet := map[string]any{
		"mcpServers": map[string]any{
			"cachepal": map[string]any{"command": exe, "args": []string{"mcp"}},
		},
	}
	body, _ := json.MarshalIndent(snippet, "", "  ")
	note := "复制配置后重启客户端。所有删除仍进系统回收站，非安全项需要先生成计划。"
	if err != nil {
		note = "无法定位可执行文件，请把 command 改成 cachepal 的实际路径。"
	}
	return MCPSetupDTO{
		Command:    exe,
		Args:       []string{"mcp"},
		ClaudeJSON: string(body),
		CursorJSON: string(body),
		CodexTOML:  fmt.Sprintf("[mcp_servers.cachepal]\ncommand = %q\nargs = [\"mcp\"]\n", exe),
		Available:  err == nil,
		ToolCount:  mcp.ToolCount(),
		Note:       note,
	}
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
