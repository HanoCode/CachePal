package startup

import "strings"

// validRunLabel 校验注册表 Run 项的值名：禁止空串与路径分隔符/NUL，
// 防止值名被拼进注册表子键路径造成越权写入。抽到跨平台文件以便单测。
func validRunLabel(label string) bool {
	return label != "" && !strings.ContainsAny(label, "\\/\x00")
}
