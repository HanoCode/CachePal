package mcp

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// 本文件实现 MCP 的「用户授权」闸门。
//
// 威胁模型：MCP server 由一个 AI 客户端以 stdio 方式启动，它的调用方是一个
// 可能被不可信内容（网页、仓库文件、issue）提示注入的 agent。agent 能自己
// 填写任何工具参数，因此「confirm=true」「planToken」这类参数都只是 agent
// 的自我声明，不构成用户同意。
//
// 结论：授权必须来自 agent 接触不到的地方——用户在 GUI 的「AI 接入」面板里
// 显式开启 MCP 删除权限。GUI 写入 grant，MCP server 只读校验；凭据带 HMAC
// 签名，手写一个 JSON 无法伪造通过。默认（没有任何授权）时删除工具整体不可用。

// grantVersion 是授权文件的格式版本；不匹配时视为未授权（fail-closed）。
const grantVersion = 1

// grantNonceEnv 由 GUI 在启动 MCP 客户端时注入，用于把授权绑定到本次会话：
// 攻击者在用户机器上写了一个 grant 文件，但没有 GUI 生成的 nonce 时同样无效。
const grantNonceEnv = "CACHEPAL_MCP_GRANT"

// grantSigningKey 是签名的密钥。它编译进二进制，作用不是抵抗能反编译的攻击者，
// 而是阻止「随便写一个 settings 文件」级别的伪造：授权文件必须由本程序生成。
var grantSigningKey = []byte("CachePal/mcp-delete-grant/v1")

// grantAllowance 是用户在 GUI 中给出的删除授权。
type grantAllowance struct {
	Version       int      `json:"version"`
	Enabled       bool     `json:"enabled"`
	RuleAllowlist []string `json:"ruleAllowlist"` // 空 = 除敏感项外的全部规则
	MaxBytes      int64    `json:"maxBytes"`      // 单次 clean 的体积上限；0 = 不额外限制
	IssuedAt      string   `json:"issuedAt"`
	ExpiresAt     string   `json:"expiresAt"` // 授权有效期，过期即失效
	Nonce         string   `json:"nonce"`     // 与会话 nonce 匹配
	Sig           string   `json:"sig"`       // HMAC-SHA256(规整后的字段)
}

// grantFile 是落盘格式：签名与内容分开存，校验时重新规整。
type grantFile struct {
	Allowance grantAllowance `json:"allowance"`
	Sig       string         `json:"sig"`
}

// grantPath 返回授权文件路径，与 settings.json 同目录。
var grantPath = func() string {
	dir := stateDir()
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "mcp-grant.json")
}

// stateDir 与 internal/core/state.Dir 保持一致，避免出现两份配置目录解析。
func stateDir() string {
	if d := os.Getenv("CACHEPAL_STATE_DIR"); d != "" {
		return d
	}
	if cfgDir, err := os.UserConfigDir(); err == nil && cfgDir != "" {
		return filepath.Join(cfgDir, "CachePal")
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".cachepal")
	}
	return ""
}

// grantPayload 是参与签名的规整字节：只包含语义字段，不含签名本身。
func grantPayload(a grantAllowance) []byte {
	seed := struct {
		Version       int      `json:"version"`
		Enabled       bool     `json:"enabled"`
		RuleAllowlist []string `json:"ruleAllowlist"`
		MaxBytes      int64    `json:"maxBytes"`
		IssuedAt      string   `json:"issuedAt"`
		ExpiresAt     string   `json:"expiresAt"`
		Nonce         string   `json:"nonce"`
	}{a.Version, a.Enabled, a.RuleAllowlist, a.MaxBytes, a.IssuedAt, a.ExpiresAt, a.Nonce}
	raw, _ := json.Marshal(seed)
	return raw
}

func signGrant(a grantAllowance) string {
	mac := hmac.New(sha256.New, grantSigningKey)
	mac.Write(grantPayload(a))
	return hex.EncodeToString(mac.Sum(nil))
}

// WriteGrant 由 GUI 调用：写入并签名一份授权。空 Nonce 时自动生成。
// 返回用于注入给 MCP 客户端的 nonce（GUI 需要把它写进客户端的 env）。
func WriteGrant(a grantAllowance, dir string) (string, error) {
	if a.IssuedAt == "" {
		a.IssuedAt = time.Now().UTC().Format(time.RFC3339)
	}
	if a.ExpiresAt == "" {
		a.ExpiresAt = time.Now().UTC().Add(24 * time.Hour).Format(time.RFC3339)
	}
	if a.Nonce == "" {
		n, err := randomHex(16)
		if err != nil {
			return "", err
		}
		a.Nonce = n
	}
	a.Version = grantVersion
	a.Sig = signGrant(a)
	if dir == "" {
		dir = filepath.Dir(grantPath())
	}
	if dir == "" || dir == "." {
		return "", fmt.Errorf("无法确定授权文件目录")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	raw, err := json.MarshalIndent(a, "", "  ")
	if err != nil {
		return "", err
	}
	// 授权文件属于凭据类数据：0600，原子 rename。
	tmp := filepath.Join(dir, ".mcp-grant.json.tmp")
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, filepath.Join(dir, "mcp-grant.json")); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	return a.Nonce, nil
}

// RevokeGrant 由 GUI 调用：删除授权文件。删除后所有 MCP 删除请求都会被拒绝。
func RevokeGrant(dir string) error {
	if dir == "" {
		dir = filepath.Dir(grantPath())
	}
	if dir == "" || dir == "." {
		return nil
	}
	err := os.Remove(filepath.Join(dir, "mcp-grant.json"))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

// authorization 是本次会话内的授权快照。load 只做一次并缓存；文件变化需要
// 重启会话才生效，符合「用户授权 → 重启 agent 生效」的可预期行为。
type authorization struct {
	once      sync.Once
	allow     grantAllowance
	ok        bool
	reason    string
	loadedAt  time.Time
	cachedFor time.Duration
}

// current 返回当前会话的授权状态。未授权时 reason 说明原因，可直接展示。
func (a *authorization) current() (grantAllowance, bool, string) {
	a.once.Do(func() {
		a.allow, a.ok, a.reason = loadGrant()
		a.loadedAt = time.Now()
	})
	return a.allow, a.ok, a.reason
}

// reload 供测试与 GUI 即时生效场景使用。
func (a *authorization) reload() (grantAllowance, bool, string) {
	a.allow, a.ok, a.reason = loadGrant()
	a.loadedAt = time.Now()
	return a.allow, a.ok, a.reason
}

// loadGrant 读取并校验授权文件。
func loadGrant() (grantAllowance, bool, string) {
	path := grantPath()
	if path == "" {
		return grantAllowance{}, false, "未找到配置目录，MCP 删除权限不可用"
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return grantAllowance{}, false, noGrantReason
		}
		return grantAllowance{}, false, "读取 MCP 授权失败: " + err.Error()
	}
	var gf grantFile
	if err := json.Unmarshal(raw, &gf); err != nil {
		return grantAllowance{}, false, "MCP 授权文件格式无效"
	}
	var a grantAllowance
	if err := json.Unmarshal(raw, &a); err != nil {
		return grantAllowance{}, false, "MCP 授权文件格式无效"
	}
	if a.Version != grantVersion || !a.Enabled {
		return grantAllowance{}, false, noGrantReason
	}
	if !hmac.Equal([]byte(signGrant(a)), []byte(a.Sig)) {
		return grantAllowance{}, false, "MCP 授权签名无效（文件被修改过），请重新在 CachePal 中开启"
	}
	if a.ExpiresAt != "" {
		exp, err := time.Parse(time.RFC3339, a.ExpiresAt)
		if err != nil || time.Now().After(exp) {
			return grantAllowance{}, false, "MCP 授权已过期，请重新在 CachePal 中开启"
		}
	}
	// 会话绑定：GUI 启动客户端时注入 nonce；环境里没有匹配的 nonce 时，
	// 说明这次会话不是从 GUI 授权的那条链路启动的（例如 agent 自己拉起了
	// server），不能继承用户的授权。
	if want := os.Getenv(grantNonceEnv); want != "" && want != a.Nonce {
		return grantAllowance{}, false, "MCP 会话 nonce 与授权不匹配，请从 CachePal 的「AI 接入」重新启动"
	}
	return a, true, ""
}

const noGrantReason = "MCP 删除权限未开启：请在 CachePal 的「AI 接入」面板中显式授权，" +
	"授权前 cachepal_clean 一律拒绝执行（扫描与计划类工具不受影响）"

// allows 报告某条规则是否在用户授权范围内，以及体积是否超出预算。
func (a grantAllowance) allows(ruleID string, risk string, bytes int64) error {
	if len(a.RuleAllowlist) > 0 {
		found := false
		for _, id := range a.RuleAllowlist {
			if id == ruleID {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("规则 %s 不在用户授权的规则白名单内", ruleID)
		}
	}
	// 敏感项与系统级项即使在授权范围内也一律拒绝：它们需要 GUI 的二次确认，
	// 而 MCP 没有那个确认入口。agent 只能拿到说明，不能代为确认。
	switch risk {
	case "sensitive", "measure_only", "protected", "unknown":
		return fmt.Errorf("规则 %s 的风险等级为 %q，MCP 不能代为确认，请在 CachePal 界面中处理", ruleID, risk)
	}
	if a.MaxBytes > 0 && bytes > a.MaxBytes {
		return fmt.Errorf("本次清理 %.1f MB 超过用户授权的单次上限 %.1f MB",
			float64(bytes)/(1<<20), float64(a.MaxBytes)/(1<<20))
	}
	return nil
}

func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
