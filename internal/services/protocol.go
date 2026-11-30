package services

import "strings"

// ProtocolScheme 是 CachePal 注册的自定义协议名（build/config.yml 的 protocols）。
const ProtocolScheme = "cachepal"

// ProtocolAction 是 cachepal:// 链接对应的动作。
type ProtocolAction string

const (
	// ActionNone 表示没有可识别的链接。
	ActionNone ProtocolAction = ""
	// ActionOpen 显示主窗口。
	ActionOpen ProtocolAction = "open"
	// ActionScan 显示主窗口并开始后台扫描。清理不经由链接触发。
	ActionScan ProtocolAction = "scan"
)

// ParseProtocolAction 在启动或二次启动参数中查找 cachepal:// 链接，返回其动作。
// 只识别 open 与 scan；未知动作（包括任何清理动作）一律忽略，
// 避免网页链接直接触发删除（DESIGN.md §3：任何清理都先过确认清单）。
func ParseProtocolAction(args []string) ProtocolAction {
	prefix := ProtocolScheme + "://"
	for _, a := range args {
		if !strings.HasPrefix(a, prefix) {
			continue
		}
		rest := strings.TrimPrefix(a, prefix)
		// 去掉查询参数与末尾斜杠，只保留动作名。
		name := strings.TrimSuffix(strings.SplitN(rest, "?", 2)[0], "/")
		switch name {
		case "open":
			return ActionOpen
		case "scan":
			return ActionScan
		}
	}
	return ActionNone
}
