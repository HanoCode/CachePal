// Package mcp 实现 CachePal 的 Model Context Protocol server（stdio 传输）。
//
// 设计约束（docs/product-review-2026-12.md §P1）：
//   - 只暴露「读」和「受闸门约束的写」两类能力，agent 无法凭空构造删除路径；
//   - 所有删除仍然走 core 的 policy → risk → veto → identity → trash 链路，
//     MCP 层不新增任何绕过通道；
//   - 非 safe 风险的清理必须携带 plan 阶段签发的 token，且 token 与当前
//     磁盘状态不一致时拒绝执行，迫使 agent 重新计划。
//
// 协议实现刻意只覆盖 MCP 客户端真正会用到的子集：initialize / ping /
// tools/list / tools/call / notifications。没有 SSE、没有资源、没有采样。
package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"sync"

	coreengine "github.com/HanoCode/CachePal/internal/core/engine"
)

// protocolVersion 是服务端最高支持的 MCP 版本。客户端请求较旧版本时按请求回显，
// 保证老客户端不会因为版本号不认识而断开。
const protocolVersion = "2025-06-18"

// supportedVersions 是服务端声明支持的协议版本集合。
var supportedVersions = map[string]bool{
	"2024-11-05": true,
	"2025-03-26": true,
	"2025-06-18": true,
}

// Server 是一个 stdio MCP server。一个客户端会话对应一个 Server 实例，
// plan token 等会话态保存在实例内，进程退出即失效。
type Server struct {
	in  io.Reader
	out io.Writer
	eng *coreengine.Engine

	plans *planStore
	// auth 是用户的删除授权快照（见 auth.go）。默认未授权时 cachepal_clean
	// 整体拒绝，授权只能由 GUI 写入，agent 无法自行获得。
	auth authorization

	mu sync.Mutex // 串行化 stdout 写入，避免并发响应交错
}

// New 构造 server。eng 必须已完成装配（规则 + 策略 + 执行器）。
func New(in io.Reader, out io.Writer, eng *coreengine.Engine) *Server {
	return &Server{in: in, out: out, eng: eng, plans: newPlanStore()}
}

// JSON-RPC 2.0 错误码。
const (
	codeParseError     = -32700
	codeInvalidRequest = -32600
	codeMethodNotFound = -32601
	codeInvalidParams  = -32602
	codeInternalError  = -32603
)

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// Serve 读取按行分隔的 JSON-RPC 消息，直到 stdin 关闭。
// 单条消息解析失败不会终止会话：返回错误响应后继续读下一行。
func (s *Server) Serve() error {
	r := bufio.NewReaderSize(s.in, 1<<20)
	for {
		line, err := r.ReadBytes('\n')
		if trimmed := bytes.TrimSpace(line); len(trimmed) > 0 {
			s.handle(trimmed)
		}
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
	}
}

func (s *Server) handle(line []byte) {
	var req rpcRequest
	if err := json.Unmarshal(line, &req); err != nil {
		// 无法解析时没有可信 id，用 null 响应（JSON-RPC 规范允许）。
		s.write(rpcResponse{JSONRPC: "2.0", ID: json.RawMessage("null"),
			Error: &rpcError{Code: codeParseError, Message: "parse error: " + err.Error()}})
		return
	}
	if req.JSONRPC != "2.0" || req.Method == "" {
		s.fail(req.ID, codeInvalidRequest, "invalid request: jsonrpc must be \"2.0\" and method is required")
		return
	}
	// 通知（无 id）不需要响应，包括 notifications/initialized。
	isNotification := len(req.ID) == 0 || string(req.ID) == "null"

	switch req.Method {
	case "initialize":
		s.result(req.ID, s.initializeResult(req.Params))
	case "ping":
		s.result(req.ID, map[string]any{})
	case "tools/list":
		s.result(req.ID, map[string]any{"tools": toolDefs()})
	case "tools/call":
		s.callTool(req.ID, req.Params)
	case "resources/list":
		s.result(req.ID, map[string]any{"resources": []any{}})
	case "prompts/list":
		s.result(req.ID, map[string]any{"prompts": []any{}})
	default:
		if isNotification {
			return
		}
		s.fail(req.ID, codeMethodNotFound, "method not found: "+req.Method)
	}
}

func (s *Server) initializeResult(params json.RawMessage) any {
	var p struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	_ = json.Unmarshal(params, &p)
	version := protocolVersion
	if supportedVersions[p.ProtocolVersion] {
		version = p.ProtocolVersion
	}
	return map[string]any{
		"protocolVersion": version,
		"capabilities": map[string]any{
			"tools": map[string]any{"listChanged": false},
		},
		"serverInfo": map[string]any{
			"name":    "cachepal",
			"title":   "CachePal",
			"version": ServerVersion,
		},
		"instructions": instructions,
	}
}

// instructions 会在 initialize 时交给客户端，作为 agent 的行为约束。
// 这是唯一能让 agent 在第一次调用前就知道「先 plan 再 clean」的位置。
const instructions = `CachePal reclaims disk space from AI-tool and developer caches.

Workflow:
1. cachepal_scan — read-only. See what is reclaimable and why.
2. cachepal_explain — read-only. Ask why a specific item is safe or risky.
3. cachepal_plan — read-only. Build a plan and receive a planToken.
4. cachepal_clean — the only tool that deletes. Every call requires confirm=true
   AND the planToken from step 3, AND the user must have enabled MCP delete
   permission in CachePal's "AI access" panel. Without that permission the tool
   is disabled; ask the user to enable it instead of retrying. sensitive and
   measure_only items can never be cleaned over MCP — hand them back to the user.

When the user asks about repositories rather than rules, use cachepal_projects:
it groups build caches (node_modules, target, .next) by project and reports git
state, so you can say which repos are safe to purge and which have uncommitted
or unpushed work.

Rules you must follow:
- Never guess rule IDs. Use IDs returned by scan/plan.
- Deletion always goes to the OS trash and is undoable; report this to the user.
- Items with risk "protected", "unknown" or "measure_only" cannot be cleaned by
  path. Explain the reason and, if a guide command exists, show it instead.
- If a tool returns stateChanged, re-run cachepal_plan; do not retry blindly.
- After cleaning, tell the user the exact bytes reclaimed and what will rebuild.`

// callTool 解析 tools/call 参数并分发。工具内部错误以 isError=true 返回，
// 而不是 JSON-RPC error：这样客户端能把失败文本交给模型继续推理。
func (s *Server) callTool(id json.RawMessage, params json.RawMessage) {
	var p struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		s.fail(id, codeInvalidParams, "invalid params: "+err.Error())
		return
	}
	handler, ok := toolHandlers[p.Name]
	if !ok {
		s.fail(id, codeInvalidParams, "unknown tool: "+p.Name)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), scanTimeout)
	defer cancel()

	out, err := handler(s, ctx, p.Arguments)
	if err != nil {
		s.result(id, toolResult{
			Content: []content{{Type: "text", Text: err.Error()}},
			IsError: true,
		})
		return
	}
	body, merr := json.MarshalIndent(out, "", "  ")
	if merr != nil {
		s.result(id, toolResult{
			Content: []content{{Type: "text", Text: "encode result: " + merr.Error()}},
			IsError: true,
		})
		return
	}
	s.result(id, toolResult{
		Content:           []content{{Type: "text", Text: string(body)}},
		StructuredContent: out,
	})
}

type content struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type toolResult struct {
	Content           []content `json:"content"`
	StructuredContent any       `json:"structuredContent,omitempty"`
	IsError           bool      `json:"isError,omitempty"`
}

func (s *Server) result(id json.RawMessage, v any) {
	raw, err := json.Marshal(v)
	if err != nil {
		s.fail(id, codeInternalError, "encode result: "+err.Error())
		return
	}
	s.write(rpcResponse{JSONRPC: "2.0", ID: normalizeID(id), Result: raw})
}

func (s *Server) fail(id json.RawMessage, code int, msg string) {
	s.write(rpcResponse{JSONRPC: "2.0", ID: normalizeID(id), Error: &rpcError{Code: code, Message: msg}})
}

func (s *Server) write(resp rpcResponse) {
	raw, err := json.Marshal(resp)
	if err != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, _ = s.out.Write(append(raw, '\n'))
	if f, ok := s.out.(interface{ Flush() error }); ok {
		_ = f.Flush()
	}
}

// normalizeID 保证响应里的 id 合法：请求缺 id 时用 null。
func normalizeID(id json.RawMessage) json.RawMessage {
	if len(id) == 0 {
		return json.RawMessage("null")
	}
	return id
}

// ToolCount 返回当前暴露的工具数，供 GUI 的「AI 接入」面板显示。
func ToolCount() int { return len(toolHandlers) }

// ServerVersion 由构建时注入（-ldflags），缺省 dev。
var ServerVersion = "dev"
