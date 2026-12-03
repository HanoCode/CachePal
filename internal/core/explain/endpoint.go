// Package explain 的端点校验。
//
// AI 解释会把用户配置的 API Key 作为 Authorization 头发往 Endpoint。这个
// 端点是用户在设置里填写的自由文本，网页里的「把这段配置粘贴进来」提示注入
// 可以诱导用户指向攻击者的服务器。因此在这里统一约束：
//
//   - 只接受 http / https；
//   - http 只允许本机回环地址（本地 Ollama、自建模型服务）；
//   - 不允许内嵌用户名/密码（URL 里的凭据会出现在日志与错误信息里）。
//
// 与 update / rule_store / appcatalog 的校验口径保持一致。
package explain

import (
	"errors"
	"net"
	"net/url"
	"strings"
)

// ValidateEndpoint 校验 AI 端点是否为允许的 http(s) 地址。
// 空串视为未配置（调用方应自行判断是否报错）。
func ValidateEndpoint(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return errors.New("AI 端点为空")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return errors.New("AI 端点不是合法的 URL")
	}
	if u.Host == "" {
		return errors.New("AI 端点必须包含主机名，例如 http://127.0.0.1:11434")
	}
	if u.User != nil {
		return errors.New("AI 端点不得内嵌用户名或密码")
	}
	switch u.Scheme {
	case "https":
		return nil
	case "http":
		if isLoopbackHost(u.Hostname()) {
			return nil
		}
		return errors.New("公网 AI 端点必须使用 HTTPS：http 会把 API Key 与请求内容明文发到网络上")
	default:
		return errors.New("AI 端点只支持 http / https")
	}
}

// isLoopbackHost 只识别字面回环地址，不做 DNS 解析，避免域名伪装。
func isLoopbackHost(host string) bool {
	host = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if host == "localhost" || host == "::1" {
		return true
	}
	if ip := net.ParseIP(strings.Trim(host, "[]")); ip != nil {
		return ip.IsLoopback()
	}
	return false
}
