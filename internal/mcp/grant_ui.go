package mcp

import (
	"encoding/json"
	"fmt"
	"os"
	"time"
)

// GrantStatusDTO 是 GUI「AI 接入」面板展示的授权状态。
type GrantStatusDTO struct {
	// Enabled 表示当前存在有效授权（签名正确、未过期、已启用）。
	Enabled bool `json:"enabled"`
	// Reason 在未授权时说明原因，可直接展示给用户。
	Reason string `json:"reason"`
	// RuleAllowlist 是用户限定可清理的规则；空表示全部非敏感规则。
	RuleAllowlist []string `json:"ruleAllowlist"`
	// MaxBytes 是单次清理的体积上限，0 表示不额外限制。
	MaxBytes int64 `json:"maxBytes"`
	// ExpiresAt 是授权过期时间（RFC3339）。
	ExpiresAt string `json:"expiresAt"`
	// Nonce 是会话绑定值；已授权时用于写入客户端配置。
	Nonce string `json:"nonce,omitempty"`
}

// GrantStatus 返回当前授权状态，供 GUI 展示与客户端配置生成使用。
// 注意：它读取的是磁盘上的授权文件，与当前 MCP server 会话是否已加载无关。
func GrantStatus() GrantStatusDTO {
	a, ok, reason := loadGrant()
	if !ok {
		// loadGrant 在 nonce 不匹配时也会失败；这里给 GUI 展示的是「授权是否存在」，
		// 因此再读一次文件本身来判断，避免 GUI 误报「未授权」。
		if raw, err := readGrantFile(); err == nil && raw.Enabled && raw.Version == grantVersion {
			return GrantStatusDTO{Enabled: true, RuleAllowlist: raw.RuleAllowlist, MaxBytes: raw.MaxBytes, ExpiresAt: raw.ExpiresAt}
		}
		return GrantStatusDTO{Enabled: false, Reason: reason}
	}
	return GrantStatusDTO{
		Enabled:       true,
		RuleAllowlist: a.RuleAllowlist,
		MaxBytes:      a.MaxBytes,
		ExpiresAt:     a.ExpiresAt,
		Nonce:         a.Nonce,
	}
}

// readGrantFile 只读解析授权文件，不做签名与过期校验。
func readGrantFile() (grantAllowance, error) {
	path := grantPath()
	if path == "" {
		return grantAllowance{}, fmt.Errorf("no config dir")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return grantAllowance{}, err
	}
	var a grantAllowance
	if err := json.Unmarshal(raw, &a); err != nil {
		return grantAllowance{}, err
	}
	return a, nil
}

// GrantOptions 是 GUI 发起授权时的参数。
type GrantOptions struct {
	// RuleAllowlist 限定可清理的规则；空表示全部非敏感规则。
	RuleAllowlist []string
	// MaxBytes 是单次清理体积上限；0 表示不额外限制。
	MaxBytes int64
	// TTLHours 是授权有效期（小时）；<=0 时默认 24。
	TTLHours int
}

// EnableGrant 由 GUI 调用：写入授权并返回会话 nonce。
// MCP server 只有在环境变量携带同一 nonce 时才会认这份授权，
// 从而把授权绑定到「用户从 CachePal 复制的那份客户端配置」。
func EnableGrant(opts GrantOptions) (string, error) {
	ttl := opts.TTLHours
	if ttl <= 0 {
		ttl = 24
	}
	return WriteGrant(grantAllowance{
		Enabled:       true,
		RuleAllowlist: opts.RuleAllowlist,
		MaxBytes:      opts.MaxBytes,
		ExpiresAt:     time.Now().UTC().Add(time.Duration(ttl) * time.Hour).Format(time.RFC3339),
	}, "")
}

// DisableGrant 由 GUI 调用：撤销授权。
func DisableGrant() error { return RevokeGrant("") }

// ClientConfig 返回某个客户端的接入配置片段。
// nonce 非空时把 CACHEPAL_MCP_GRANT 一并写进 env，使该客户端继承用户授权；
// nonce 为空（未授权）时不写 env，MCP 的删除工具保持禁用。
func ClientConfig(client, exe, nonce string) string {
	server := map[string]any{"command": exe, "args": []string{"mcp"}}
	if nonce != "" {
		server["env"] = map[string]any{grantNonceEnv: nonce}
	}
	switch client {
	case "codex":
		out := fmt.Sprintf("[mcp_servers.cachepal]\ncommand = %q\nargs = [\"mcp\"]\n", exe)
		if nonce != "" {
			out += fmt.Sprintf("\n[mcp_servers.cachepal.env]\n%s = %q\n", grantNonceEnv, nonce)
		}
		return out
	default:
		body, _ := json.MarshalIndent(map[string]any{
			"mcpServers": map[string]any{"cachepal": server},
		}, "", "  ")
		return string(body)
	}
}
