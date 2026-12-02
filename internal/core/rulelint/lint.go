// Package rulelint 检查内置规则是否还能命中真实的磁盘位置。
//
// 103 条规则是随工具版本一起长大的：某个 agent 改了缓存目录、某个包管理器
// 换了路径、某个系统组件被移除，规则就悄悄失效了。失效的规则不会报错，
// 只会让「扫描结果越来越少」，而用户和开发者都看不出原因。
//
// 这里做静态体检，不扫全盘：
//   - 路径的字面前缀是否还存在（`~/.claude/projects/**/*.jsonl` 只看 `~/.claude/projects`）；
//   - 规则是否有任何可执行目标（paths / command / discover）；
//   - 结构性错误（重复 id、exclude 覆盖全部路径、命令型规则缺命令）。
//
// 两个关键判断，避免把「正常」误报成「坏了」：
//  1. 跨平台路径：一条规则常同时声明 macOS / Windows / Linux 三套路径。
//     在 macOS 上不能把 `~/AppData/...` 判成失效，因此先按路径形态推断平台。
//  2. 「工具没装」与「工具装了但路径没了」是两件事。前者是 info，后者才是
//     规则腐烂的信号（warn）：判据是最近一个存在的祖先目录是否具体
//     （不是 home、不是 ~/.cache 这类通用根）。
package rulelint

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/HanoCode/CachePal/internal/core/rule"
)

// Severity 是问题的严重程度。
const (
	// SeverityError: 规则结构性错误，永远不可能正确工作。
	SeverityError = "error"
	// SeverityWarn: 规则可用但可疑（工具目录存在、缓存路径却没了）。
	SeverityWarn = "warn"
	// SeverityInfo: 仅供参考（当前平台不适用、工具未安装）。
	SeverityInfo = "info"
)

// Issue 是一条体检结论。
type Issue struct {
	RuleID   string `json:"ruleId"`
	RuleName string `json:"ruleName,omitempty"`
	Severity string `json:"severity"`
	Code     string `json:"code"`
	Message  string `json:"message"`
	// Path 是触发该问题的具体路径（结构性问题上为空）。
	Path string `json:"path,omitempty"`
	// Anchor 是最近一个存在的祖先目录，用来解释「为什么这样判断」。
	Anchor string `json:"anchor,omitempty"`
}

// Result 是一次规则体检的结果。
type Result struct {
	Goos string `json:"goos"`
	Home string `json:"home"`
	// Total 是注册表里的规则总数。
	Total int `json:"total"`
	// Applicable 是当前平台适用的规则数。
	Applicable int `json:"applicable"`
	// WithTargets 是至少有一个现存目标的规则数。
	WithTargets int `json:"withTargets"`
	// WithoutTargets 是适用但当前没有任何现存目标的规则数。
	// 这通常意味着对应工具没装，不等于规则写错了。
	WithoutTargets int            `json:"withoutTargets"`
	Issues         []Issue        `json:"issues"`
	Counts         map[string]int `json:"countsBySeverity"`
	ByCode         map[string]int `json:"countsByCode"`
	Note           string         `json:"note,omitempty"`
}

// Run 体检整个注册表。home 为空时取当前用户主目录；goos 为空时取 runtime.GOOS。
func Run(reg *rule.Registry, home, goos string) *Result {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if goos == "" {
		goos = runtime.GOOS
	}
	res := &Result{
		Goos:   goos,
		Home:   home,
		Total:  len(reg.Rules),
		Issues: []Issue{},
		Counts: map[string]int{},
		ByCode: map[string]int{},
	}
	seen := map[string]bool{}

	for _, r := range reg.Rules {
		if seen[r.ID] {
			res.add(Issue{RuleID: r.ID, RuleName: r.Name, Severity: SeverityError, Code: "duplicateId",
				Message: "rule id is declared more than once; only the first one is reachable"})
		}
		seen[r.ID] = true

		if !r.AppliesToPlatform(goos) {
			res.add(Issue{RuleID: r.ID, RuleName: r.Name, Severity: SeverityInfo, Code: "otherPlatform",
				Message: "rule does not apply on " + goos})
			continue
		}
		res.Applicable++

		if strings.TrimSpace(r.Impact) == "" {
			res.add(Issue{RuleID: r.ID, RuleName: r.Name, Severity: SeverityWarn, Code: "noImpact",
				Message: "impact is empty; the UI shows no explanation for what deletion costs"})
		}

		if checkTargets(res, r, home, goos, reg) {
			res.WithTargets++
		} else {
			res.WithoutTargets++
		}
	}

	switch {
	case res.ByCode["pathGone"] > 0:
		res.Note = "pathGone means the tool directory still exists but the cache path is gone: the tool likely changed its layout and the rule needs updating"
	case res.WithoutTargets > 0:
		res.Note = "withoutTargets usually means the tool is not installed on this machine, not that the rule is wrong"
	}
	return res
}

// checkTargets 检查一条规则是否有现存目标，并记录路径级问题。
//
// paths 与 command 可以同时声明：包管理器缓存通常用 command 清理、用 paths
// 测量体量。此时存活与否看 paths，command 缺失只降级为警告。
func checkTargets(res *Result, r rule.Rule, home, goos string, reg *rule.Registry) bool {
	alive := false
	switch {
	case r.IsDiscovered():
		alive = checkDiscoverRoots(res, r, home)
	case len(r.Paths) > 0:
		alive = checkPaths(res, r, home, goos, reg)
	}

	if len(r.Command) > 0 {
		if _, err := exec.LookPath(r.Command[0]); err != nil {
			severity := SeverityWarn
			if !alive && len(r.Paths) == 0 && !r.IsDiscovered() {
				severity = SeverityError
			}
			res.add(Issue{RuleID: r.ID, RuleName: r.Name, Severity: severity, Code: "missingCommand",
				Message: "cleanup command is not installed: " + r.Command[0]})
		} else if !alive && len(r.Paths) == 0 && !r.IsDiscovered() {
			alive = true
		}
	}

	if !r.IsDiscovered() && len(r.Paths) == 0 && len(r.Command) == 0 {
		res.add(Issue{RuleID: r.ID, RuleName: r.Name, Severity: SeverityError, Code: "noTarget",
			Message: "rule declares no paths, no command and no discover_roots; it can never match anything"})
		return false
	}
	return alive
}

// checkPaths 检查路径型规则的现存目标。
func checkPaths(res *Result, r rule.Rule, home, goos string, reg *rule.Registry) bool {
	alive := false
	for _, p := range r.Paths {
		expanded := expandHome(p, home)
		if expanded == "" {
			continue
		}
		// 跨平台规则：跳过明显属于其它平台的路径，否则 macOS 上会把
		// Windows 路径全判成失效（规则里一半是这种三平台并列写法）。
		if plat := pathPlatform(expanded); plat != "" && plat != goos {
			continue
		}
		prefix, _ := staticPrefix(expanded)
		if prefix == "" {
			continue
		}
		if _, err := os.Stat(prefix); err == nil {
			alive = true
			continue
		}
		anchor, specific := existingAnchor(prefix, home)
		if !specific {
			res.add(Issue{RuleID: r.ID, RuleName: r.Name, Severity: SeverityInfo, Code: "pathMissing",
				Message: "not present on this machine; the tool is probably not installed",
				Path:    prefix, Anchor: anchor})
			continue
		}
		res.add(Issue{RuleID: r.ID, RuleName: r.Name, Severity: SeverityWarn, Code: "pathGone",
			Message: "the tool directory exists but this cache path does not; the tool may have changed its layout",
			Path:    prefix, Anchor: anchor})
	}

	for _, p := range r.Paths {
		if isProtected(expandHome(p, home), reg) {
			res.add(Issue{RuleID: r.ID, RuleName: r.Name, Severity: SeverityWarn, Code: "protectedPath",
				Message: "path overlaps a protected location; policy will refuse to delete it", Path: p})
		}
	}
	for _, ex := range r.Exclude {
		for _, p := range r.Paths {
			if expandHome(ex, home) == expandHome(p, home) {
				res.add(Issue{RuleID: r.ID, RuleName: r.Name, Severity: SeverityError, Code: "excludeAll",
					Message: "exclude pattern equals a path pattern; nothing would ever be cleaned", Path: ex})
			}
		}
	}
	return alive
}

// checkDiscoverRoots 检查发现式规则的搜索根。至少一个根存在才算有目标。
func checkDiscoverRoots(res *Result, r rule.Rule, home string) bool {
	if len(r.DiscoverRoots) == 0 {
		res.add(Issue{RuleID: r.ID, RuleName: r.Name, Severity: SeverityError, Code: "noTarget",
			Message: "discover rule declares no discover_roots"})
		return false
	}
	for _, root := range r.DiscoverRoots {
		if info, err := os.Stat(expandHome(root, home)); err == nil && info.IsDir() {
			return true
		}
	}
	res.add(Issue{RuleID: r.ID, RuleName: r.Name, Severity: SeverityWarn, Code: "noDiscoverRoot",
		Message: "none of the discover_roots exist; the rule can never find a project",
		Path:    strings.Join(r.DiscoverRoots, ",")})
	return false
}

// existingAnchor 向上找到最近一个存在的祖先目录，并判断它是否「具体」。
//
// 具体 = 不是 home、不是文件系统根、也不是 ~/.cache / ~/Library/Caches /
// ~/.config 这类通用容器。只有具体祖先存在、目标却缺失，才说明工具装过、
// 但缓存位置变了——这才是规则腐烂。
func existingAnchor(p, home string) (anchor string, specific bool) {
	dir := filepath.Dir(p)
	for {
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			return dir, isSpecificDir(dir, home)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}
		dir = parent
	}
}

// genericContainers 是「存在也不说明任何工具装过」的通用目录。
var genericContainers = map[string]bool{
	".cache":  true,
	".config": true,
	".local":  true,
	"Caches":  true, // ~/Library/Caches
	"Library": true, // ~/Library
}

func isSpecificDir(dir, home string) bool {
	clean := filepath.Clean(dir)
	if clean == "/" || clean == filepath.Clean(home) {
		return false
	}
	// Windows 盘符根。
	if len(clean) == 3 && clean[1] == ':' && (clean[2] == '\\' || clean[2] == '/') {
		return false
	}
	if genericContainers[filepath.Base(clean)] {
		return false
	}
	// 用户目录的父目录（/Users、/home）不算具体。
	if home != "" && clean == filepath.Dir(filepath.Clean(home)) {
		return false
	}
	return true
}

// pathPlatform 按路径形态推断它属于哪个平台；无法判断时返回空串。
// 这是启发式：规则文件没有给单个路径标注平台，只能从写法上看。
func pathPlatform(p string) string {
	lower := strings.ToLower(p)
	switch {
	case strings.Contains(lower, "appdata"),
		strings.Contains(lower, "programdata"),
		strings.Contains(p, `\`),
		len(p) > 2 && p[1] == ':' && (p[2] == '\\' || p[2] == '/'):
		return "windows"
	case strings.HasPrefix(lower, "~/library"),
		strings.Contains(lower, "/library/"),
		strings.Contains(lower, "com.apple"),
		strings.HasPrefix(lower, "/users/"),
		strings.HasPrefix(lower, "/applications/"),
		// macOS 的临时目录与 /var 私有视图，必须先于下面的 Linux /var/ 规则判断。
		strings.HasPrefix(lower, "/var/folders/"),
		strings.HasPrefix(lower, "/private/var/"):
		return "darwin"
	case strings.HasPrefix(lower, "/var/"),
		strings.HasPrefix(lower, "/etc/"),
		strings.HasPrefix(lower, "/usr/"),
		strings.HasPrefix(lower, "/home/"),
		strings.HasPrefix(lower, "/opt/"),
		strings.HasPrefix(lower, "/snap/"),
		strings.HasPrefix(lower, "/mnt/"):
		return "linux"
	}
	return ""
}

// staticPrefix 截取 glob 模式里第一个通配符之前的字面前缀。
// 没有通配符时返回完整路径，hasGlob=false。
func staticPrefix(p string) (prefix string, hasGlob bool) {
	idx := strings.IndexAny(p, "*?[")
	if idx < 0 {
		return p, false
	}
	prefix = p[:idx]
	// 退到最后一个分隔符，避免把半截文件名当目录。
	if cut := strings.LastIndexAny(prefix, `/\`); cut >= 0 {
		prefix = prefix[:cut]
	}
	if prefix == "" {
		return "", true
	}
	return prefix, true
}

func expandHome(p, home string) string {
	if p == "~" {
		return home
	}
	if strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		if home == "" {
			return ""
		}
		return filepath.Join(home, p[2:])
	}
	return p
}

// isProtected 判断路径是否落在注册表声明的保护位置上。
func isProtected(p string, reg *rule.Registry) bool {
	clean := filepath.Clean(p)
	for _, exact := range reg.Protected {
		if filepath.Clean(exact) == clean {
			return true
		}
	}
	for _, prefix := range reg.ProtectedPaths {
		base := filepath.Clean(prefix)
		if base == clean || strings.HasPrefix(clean, base+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

func (r *Result) add(i Issue) {
	r.Issues = append(r.Issues, i)
	r.Counts[i.Severity]++
	r.ByCode[i.Code]++
}
