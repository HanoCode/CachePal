//go:build !js

// 判定与路径解析是纯函数（不碰注册表），跨平台编译便于本机单测。
// Windows 专属的 Scan/Delete/BackupDir 在 _windows 文件。

package contextmenu

import (
	"os"
	"path/filepath"
	"strings"
)

// ScanTarget 是一个右键菜单位置：scope 是稳定英文 id，RelPath 相对 Classes 根。
// shell 是传统写法（命令在 command 子键），shellex 是 COM 处理器（命令是 CLSID 指向的 DLL）。
type ScanTarget struct {
	Scope   string
	RelPath string
}

// ScanTargets 与 DeleteableParents 一一对应：改这里必须同步白名单，否则扫得到删不掉。
var ScanTargets = []ScanTarget{
	{"file", `*\shell`},
	{"folder", `Directory\shell`},
	// Directory\Background 是文件夹窗口里的空白处，不是桌面壁纸那一处。
	{"background", `Directory\Background\shell`},
	{"drive", `Drive\shell`},
	{"library", `LibraryFolder\Background\shell`},
	{"file", `*\shellex\ContextMenuHandlers`},
	{"folder", `Directory\shellex\ContextMenuHandlers`},
	{"background", `Directory\Background\shellex\ContextMenuHandlers`},
	{"folder", `Folder\shellex\ContextMenuHandlers`},
	{"drive", `Drive\shellex\ContextMenuHandlers`},
	{"file", `AllFilesystemObjects\shellex\ContextMenuHandlers`},
}

// deletableParents 是允许删除的父路径（小写，不含 hive）。必须命中其中之一且后面只跟一级键名。
var deletableParents = []string{
	`software\classes\*\shell\`,
	`software\classes\directory\shell\`,
	`software\classes\directory\background\shell\`,
	`software\classes\drive\shell\`,
	`software\classes\libraryfolder\background\shell\`,
	`software\classes\*\shellex\contextmenuhandlers\`,
	`software\classes\directory\shellex\contextmenuhandlers\`,
	`software\classes\directory\background\shellex\contextmenuhandlers\`,
	`software\classes\folder\shellex\contextmenuhandlers\`,
	`software\classes\drive\shellex\contextmenuhandlers\`,
	`software\classes\allfilesystemobjects\shellex\contextmenuhandlers\`,
}

// IsDeletableSubpath 校验子路径是否落在允许清理的右键菜单位置内（入参需已小写）。
// 这是删除命令的安全阀：前端只回传 id/root/subpath，不校验就能删注册表任意键。
func IsDeletableSubpath(subpath string) bool {
	lower := strings.ToLower(subpath)
	for _, parent := range deletableParents {
		if name, ok := strings.CutPrefix(lower, parent); ok && name != "" && !strings.Contains(name, `\`) {
			return true
		}
	}
	return false
}

// IsCOMHandlerPath 判断子路径是否是 COM 处理器位置。
func IsCOMHandlerPath(subpath string) bool {
	return strings.Contains(strings.ToLower(subpath), `\shellex\contextmenuhandlers`)
}

// ExpandEnvVars 展开命令/路径里的 %NAME% 环境变量；未定义变量原样保留，
// 落单的 % 按普通字符处理。不用固定名单 —— 右键命令里常见 %LOCALAPPDATA%。
func ExpandEnvVars(s string) string {
	var b strings.Builder
	for rest := s; ; {
		start := strings.Index(rest, "%")
		if start < 0 {
			b.WriteString(rest)
			break
		}
		b.WriteString(rest[:start])
		after := rest[start+1:]
		if end := strings.Index(after, "%"); end > 0 {
			name := after[:end]
			if value, ok := os.LookupEnv(name); ok && value != "" {
				b.WriteString(value)
			} else {
				b.WriteString("%")
				b.WriteString(name)
				b.WriteString("%")
			}
			rest = after[end+1:]
			continue
		}
		b.WriteString("%")
		rest = after
	}
	return b.String()
}

// ClassifyExeStatus 三态判定：只有「给出了路径、文件却不在」才算失效。
func ClassifyExeStatus(exePath string) ExeStatus {
	if strings.TrimSpace(exePath) == "" {
		return ExeUnknown
	}
	if _, err := os.Stat(exePath); err == nil {
		return ExeOK
	}
	return ExeMissing
}

// StatusRank 排序权重：失效在前，正常居中，判不出垫底。
func StatusRank(s ExeStatus) uint8 {
	switch s {
	case ExeMissing:
		return 0
	case ExeOK:
		return 1
	default:
		return 2
	}
}

// LooksLikeCLSID 是否形如 {90AA3A4E-1CBA-4233-B8BB-535773D48449}。
func LooksLikeCLSID(value string) bool {
	v := strings.TrimSpace(value)
	return len(v) == 38 && strings.HasPrefix(v, "{") && strings.HasSuffix(v, "}")
}

// isDelegateExecutor 委托执行器本身一定存在，真目标在参数里，单看 exe 判不出有效性。
func isDelegateExecutor(token string) bool {
	lower := strings.ToLower(token)
	for _, name := range []string{"rundll32", "msiexec", "regsvr32", "wscript", "cscript"} {
		if strings.Contains(lower, name) {
			return true
		}
	}
	return false
}

func isExePath(candidate string) bool {
	return len(candidate) > 4 && strings.HasSuffix(strings.ToLower(candidate), ".exe")
}

// IsAbsolutePath 绝对路径（盘符开头或 UNC \\server\share）。
func IsAbsolutePath(token string) bool {
	if strings.HasPrefix(token, `\`) {
		return true
	}
	return len(token) >= 3 && token[1] == ':' && (token[2] == '\\' || token[2] == '/') &&
		(token[0] >= 'a' && token[0] <= 'z' || token[0] >= 'A' && token[0] <= 'Z')
}

func firstToken(command string) string {
	if fields := strings.Fields(command); len(fields) > 0 {
		return fields[0]
	}
	return command
}

// ResolveBareModule 把裸文件名（mscoree.dll、cmd.exe）补全成真实路径。
// 依次查 System32 / SysWOW64 / 系统根 / PATH；都没有就返回空，让调用方判 Unknown ——
// 绝不返回拼出来的路径，靠 PATH 解析的第三方命令会被误判成「文件已不存在」。
func ResolveBareModule(name string) string {
	if strings.ContainsAny(name, `\/`) {
		return name
	}
	systemRoot := os.Getenv("SystemRoot")
	if systemRoot == "" {
		systemRoot = `C:\Windows`
	}
	root := filepath.Clean(systemRoot)
	for _, candidate := range []string{
		filepath.Join(root, "System32", name),
		filepath.Join(root, "SysWOW64", name),
		filepath.Join(root, name),
	} {
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
	}
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		candidate := filepath.Join(dir, name)
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
	}
	return ""
}

// findExistingExePrefix 在「路径带空格却没加引号」的命令里按空白逐段拼回真正的 exe。
// 只认「以 .exe 结尾且文件真实存在」的候选，找不到返回空 —— 不猜，猜错就是误删。
func findExistingExePrefix(command string) string {
	var candidate string
	for _, part := range strings.Fields(command) {
		if candidate != "" {
			candidate += " "
		}
		candidate += part
		if isExePath(candidate) {
			if _, err := os.Stat(candidate); err == nil {
				return candidate
			}
		}
	}
	return ""
}

// ExtractExePath 从命令串提取可判定的 exe 路径；返回空表示 Unknown，绝不等于「文件不存在」。
// 处理带引号、带空格无引号、环境变量、裸系统 exe 四种常见写法。
func ExtractExePath(command string) string {
	raw := strings.TrimSpace(command)
	if raw == "" {
		return ""
	}
	expanded := ExpandEnvVars(raw)
	if isDelegateExecutor(firstToken(expanded)) {
		return ""
	}
	if strings.HasPrefix(expanded, `"`) {
		if end := strings.Index(expanded[1:], `"`); end >= 0 {
			if path := strings.TrimSpace(expanded[1 : end+1]); path != "" {
				return path
			}
		}
		// 只有开引号（注册表写坏了）时退回裸路径处理。
	}
	if found := findExistingExePrefix(expanded); found != "" {
		return found
	}
	token := firstToken(expanded)
	if IsAbsolutePath(token) {
		return token
	}
	if isExePath(token) && !strings.ContainsAny(token, `\/`) {
		return ResolveBareModule(token)
	}
	return ""
}

// HandlerClsid 从 COM 处理器键取 CLSID：键名本身就是 CLSID，或默认值是 CLSID。
func HandlerClsid(keyName, defaultValue string) string {
	if LooksLikeCLSID(keyName) {
		return strings.TrimSpace(keyName)
	}
	if LooksLikeCLSID(defaultValue) {
		return strings.TrimSpace(defaultValue)
	}
	return ""
}
