package appcatalog

import (
	"path"
	"sort"
	"strings"
)

// 上游 zap 路径的清洗规则。
//
// cask 的 zap 块由社区维护，格式正确不代表适合 CachePal 使用：其中混有
// 系统共享目录、用户文档目录和通配条目。这些规则在这里一次性执行，保证
// 入库的每一条都是「某应用专属 + 低风险」的精确路径。
//
// 清洗只在生成期（genAppCatalog）与加载期（loadPack）各跑一遍：生成期保证
// 内置库干净，加载期防住远程包的数据问题。

// sharedZapDirs 是跨应用共享的目录前缀。落在这里的条目属于多个应用
// （或属于系统），不能当作「某应用的残留」单独删除。
//
// 注意不在此列的目录：/Library/LaunchDaemons 虽然由 root 持有、CachePal
// 删不了（safety 会拦），但其中形如 com.foo.bar.plist 的文件确实唯一属于
// 某个应用；保留它们能让 UI 如实反映上游声明，删除仍由 safety 拒绝。
var sharedZapDirs = []string{
	// LaunchServices 的「打开方式」最近文档列表：所有应用共用一份。
	"~/Library/Application Support/com.apple.sharedfilelist/",
	"~/Library/Application Support/com.apple.backgroundtaskmanagement/",
	"~/Library/Application Support/CrashReporter/",
	"~/Library/Caches/com.apple.helpd/",
	"~/Library/Caches/com.plausiblelabs.crashreporter.data/",
	"~/Library/Caches/SentryCrash/",
	"~/Library/Preferences/ByHost/",
	"/Library/LaunchAgents/",
	"/Library/Application Support/",
	"~/Library/Group Containers/",
}

// userDocDirs 是用户文档类目录。上游确实会声明这里的数据（例如某应用
// 导出的工程文件），但这些是用户自己创建的内容，不应进入「残留清理」。
var userDocDirs = []string{
	"~/Documents/",
	"~/Desktop/",
	"~/Downloads/",
	"~/Movies/",
	"~/Music/",
	"~/Pictures/",
	"/Users/Shared/",
}

// genericZapNames 是过于通用的路径末段：它们不可能唯一指向某个应用，
// 命中即丢弃（否则等于把「某个叫 Cache 的目录」登记为可删）。
var genericZapNames = map[string]bool{
	"cache": true, "caches": true, "logs": true, "log": true,
	"temp": true, "tmp": true, "library": true, "preferences": true,
	"application support": true, "containers": true, "config": true,
	"data": true, "settings": true, "themes": true, "plugins": true,
	"extensions": true, "backup": true, "backups": true, "update": true,
	"updates": true, "crash": true, "crashes": true, "local storage": true,
	"indexeddb": true, "webdata": true, "saved application state": true,
}

// CleanZapPath 归一化并校验一条上游声明的残留路径。
// 返回空字符串表示该条目不可入库。只做纯字符串处理，不访问文件系统。
//
// 归一化：去空白、统一为 / 分隔、折叠重复分隔符、去掉尾部斜杠
// （含 Developer/Applications/x.app 这类以 .app 结尾的条目）。
// 保留 ~ 前缀与大小写：macOS 的 Library 默认大小写不敏感，但路径展示
// 需要与上游声明一致。
func CleanZapPath(raw string) string {
	p := strings.TrimSpace(raw)
	p = strings.ReplaceAll(p, "\r", "")
	if p == "" {
		return ""
	}
	// 只接受以 ~ 开头的家目录路径或绝对路径；相对路径语义不明，丢弃。
	if !strings.HasPrefix(p, "~") && !strings.HasPrefix(p, "/") {
		return ""
	}
	p = collapseSlashes(p)
	p = strings.TrimSuffix(p, "/")
	if p == "" || p == "~" || p == "/" {
		return ""
	}
	// 禁止通配符与变量展开：定位到具体路径才能做身份复核。
	if strings.ContainsAny(p, "*?[]{}") || strings.Contains(p, "$") {
		return ""
	}
	// 禁止 .. 穿越。
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return ""
		}
	}
	// 禁止控制字符（远程包可能携带脏数据）。
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return ""
		}
	}
	// 必须至少有三级（如 ~/Library/Caches/xxx）；过浅的路径覆盖范围太大。
	if len(strings.Split(strings.TrimPrefix(p, "~/"), "/")) < 2 && !strings.HasPrefix(p, "/") {
		return ""
	}
	lower := strings.ToLower(p)
	for _, prefix := range sharedZapDirs {
		if strings.HasPrefix(lower, strings.ToLower(prefix)) {
			return ""
		}
	}
	for _, prefix := range userDocDirs {
		if strings.HasPrefix(lower, strings.ToLower(prefix)) {
			return ""
		}
	}
	base := strings.ToLower(path.Base(p))
	if base == "" || base == ".app" || genericZapNames[base] {
		return ""
	}
	// 只保留「文件或应用专属目录」：末段至少 4 个字符，避免 /a/b~ 这类噪声。
	if len([]rune(strings.TrimSuffix(base, ".plist")+strings.TrimSuffix(base, ".app"))) < 4 {
		return ""
	}
	return p
}

// collapseSlashes 去掉多余的连续分隔符（只处理路径部分，不碰 ~）。
func collapseSlashes(p string) string {
	for strings.Contains(p, "//") {
		p = strings.ReplaceAll(p, "//", "/")
	}
	return p
}

// cleanZapList 对一组 zap 路径执行清洗并去重排序（保证生成文件稳定）。
func cleanZapList(raw []string) []string {
	if len(raw) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(raw))
	out := make([]string, 0, len(raw))
	for _, r := range raw {
		p := CleanZapPath(r)
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// CleanForBuild 是生成器调用的清洗入口：执行与运行时完全相同的规则，
// 并额外裁掉内置库里用不上的字段，控制二进制体积。
//
// 裁掉 Homepage（匹配与展示都不需要；如需跳转官网，可用 cask token
// 拼 formulae.brew.sh 链接）。描述字段保留，英文档需要。
func CleanForBuild(c Catalog) Catalog {
	cleanCatalog(&c)
	for i := range c.Winget {
		c.Winget[i].Homepage = ""
	}
	return c
}

// cleanCatalog 对整个内置库执行清洗与字段归一化。
// 生成期和加载期共用，保证两条路径得到完全相同的结果。
func cleanCatalog(c *Catalog) {
	if c == nil {
		return
	}
	casks := make([]Cask, 0, len(c.Casks))
	for _, ck := range c.Casks {
		ck.Token = strings.TrimSpace(ck.Token)
		ck.Name = strings.TrimSpace(ck.Name)
		ck.Desc = strings.TrimSpace(ck.Desc)
		if ck.Token == "" {
			continue
		}
		apps := make([]string, 0, len(ck.Apps))
		for _, a := range ck.Apps {
			a = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(a), ".app"))
			if a != "" {
				apps = append(apps, a)
			}
		}
		ck.Apps = apps
		ck.Zap = cleanZapList(ck.Zap)
		// 既没有 app 名也没有可用残留路径的记录对 CachePal 没有价值。
		if len(ck.Apps) == 0 && len(ck.Zap) == 0 {
			continue
		}
		casks = append(casks, ck)
	}
	c.Casks = casks

	winget := make([]Winget, 0, len(c.Winget))
	for _, w := range c.Winget {
		w.ID = strings.TrimSpace(w.ID)
		w.Name = strings.TrimSpace(w.Name)
		w.Publisher = strings.TrimSpace(w.Publisher)
		w.ShortDesc = strings.TrimSpace(w.ShortDesc)
		w.Homepage = strings.TrimSpace(w.Homepage)
		if w.ID == "" || w.Name == "" {
			continue
		}
		winget = append(winget, w)
	}
	c.Winget = winget
}
