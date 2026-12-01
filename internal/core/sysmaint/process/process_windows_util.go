//go:build windows

package process

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

// userEnvName 返回当前用户名（USERNAME），供 CurrentUser 与属主匹配。
func userEnvName() string { return os.Getenv("USERNAME") }

// sameWindowsUser 判断 tasklist 的 "DOMAIN\user" 是否与当前用户名同尾段。
func sameWindowsUser(listed, current string) bool {
	listed = strings.ToLower(strings.TrimSpace(listed))
	current = strings.ToLower(strings.TrimSpace(current))
	if listed == "" || current == "" {
		return false
	}
	if i := strings.LastIndex(listed, `\`); i >= 0 {
		listed = listed[i+1:]
	}
	return listed == current
}

// parseWindowsMemory 把 "12,345 K" / "12,345.5 MB" 解析成字节；解析失败返回 0。
func parseWindowsMemory(s string) int64 {
	s = strings.TrimSpace(s)
	s = strings.TrimSuffix(s, `"`)
	mult := int64(1024) // 默认 K
	switch {
	case strings.HasSuffix(s, " MB"):
		mult = 1024 * 1024
		s = strings.TrimSuffix(s, " MB")
	case strings.HasSuffix(s, " K"):
		s = strings.TrimSuffix(s, " K")
	case strings.HasSuffix(s, " GB"):
		mult = 1024 * 1024 * 1024
		s = strings.TrimSuffix(s, " GB")
	}
	s = strings.ReplaceAll(strings.TrimSpace(s), ",", "")
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0
	}
	return int64(v * float64(mult))
}

// parseCSVLine 极简 CSV 解析：处理双引号包裹与逗号分隔，不支持转义引号
// （tasklist 输出的标题字段不含引号，够用）。
func parseCSVLine(line string) []string {
	var fields []string
	var cur strings.Builder
	inQuotes := false
	for _, r := range line {
		switch {
		case r == '"':
			inQuotes = !inQuotes
		case r == ',' && !inQuotes:
			fields = append(fields, cur.String())
			cur.Reset()
		default:
			cur.WriteRune(r)
		}
	}
	fields = append(fields, cur.String())
	return fields
}

// windowsSelfPID 返回当前进程 PID（kernel32 GetCurrentProcessId）。
func windowsSelfPID() (int32, error) {
	kernel32 := syscall.NewLazyDLL("kernel32.dll")
	proc := kernel32.NewProc("GetCurrentProcessId")
	ret, _, _ := proc.Call()
	if ret == 0 {
		return 0, ErrUnsupported
	}
	return int32(ret), nil
}

var _ = exec.Command // 保留 import 引用（List 里已用；此处防御性占位）
var _ = unsafe.Pointer(nil)
