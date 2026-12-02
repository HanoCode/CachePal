package uninstall

import "strings"

// parseWindowsCommand 按 Windows 引号规则拆分命令行；不支持环境变量展开，
// 含未解析变量的命令一律拒绝（避免把变量交给 shell 展开）。
func parseWindowsCommand(raw string) ([]string, bool) {
	if strings.ContainsAny(raw, "%") {
		return nil, false
	}
	var out []string
	var cur strings.Builder
	inQuote := false
	for _, r := range raw {
		switch {
		case r == '"':
			inQuote = !inQuote
		case (r == ' ' || r == '\t' || r == '\r' || r == '\n') && !inQuote:
			if cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteRune(r)
		}
	}
	if inQuote || cur.Len() > 0 {
		if inQuote {
			return nil, false
		}
		out = append(out, cur.String())
	}
	return out, true
}

// msiUninstallArgv 把注册表的 /I{GUID}（安装/修复）改为 /X{GUID}（卸载）。
// 只接受标准 GUID，避免把任意参数拼进命令。
func msiUninstallArgv(argv []string) []string {
	const guidLen = 38 // {8-4-4-4-12}
	for i, arg := range argv {
		flag := strings.ToLower(arg)
		if !strings.HasPrefix(flag, "/i") && !strings.HasPrefix(flag, "/x") {
			continue
		}
		guid := arg[2:]
		if len(guid) != guidLen || guid[0] != '{' || guid[guidLen-1] != '}' {
			return nil
		}
		for _, c := range guid[1 : guidLen-1] {
			if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') && c != '-' {
				return nil
			}
		}
		out := []string{argv[0], "/X" + guid, "/passive", "/norestart"}
		if len(argv) > i+1 {
			out = append(out, argv[i+1:]...)
		}
		return out
	}
	return nil
}
