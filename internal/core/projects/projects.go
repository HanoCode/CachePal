// Package projects 按「项目」而不是「规则」重新组织构建缓存，并附上 git 状态。
//
// 深度清理里 proj-* 规则会把 12 个仓库的 .next/cache 聚成一行，用户看不出
// 哪一行属于哪个项目、哪个项目正在开发。这里反转维度：一个项目一条记录，
// 带上它全部的构建缓存与工作树状态，回答「这个仓库现在能不能清」。
package projects

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/HanoCode/CachePal/internal/core/gitstate"
	"github.com/HanoCode/CachePal/internal/core/rule"
	"github.com/HanoCode/CachePal/internal/core/scan"
)

// minProjectMB 是项目进入报告的默认门槛，避免列出几十个空项目。
const minProjectMB = 50

// Cache 是项目内的一个可清理缓存目录。
type Cache struct {
	RuleID    string `json:"ruleId"`
	RuleName  string `json:"ruleName"`
	Path      string `json:"path"`
	SizeBytes int64  `json:"sizeBytes"`
	ItemCount int    `json:"itemCount"`
}

// Project 是一个被发现的项目及其缓存与 git 状态。
type Project struct {
	Root       string         `json:"root"`
	Name       string         `json:"name"`
	TotalBytes int64          `json:"totalBytes"`
	Caches     []Cache        `json:"caches"`
	Git        gitstate.State `json:"git"`
	// Verdict: clean | review | blocked
	Verdict string `json:"verdict"`
	Reason  string `json:"reason"`
}

// Report 是一次项目维度扫描的结果。
type Report struct {
	ScannedAt  string    `json:"scannedAt"`
	Roots      []string  `json:"roots"`
	Projects   []Project `json:"projects"`
	TotalBytes int64     `json:"totalBytes"`
	// SafeBytes 是 verdict=clean 的项目缓存总量，即「无需确认就能清」的部分。
	SafeBytes int64          `json:"safeBytes"`
	Counts    map[string]int `json:"countsByVerdict"`
	Note      string         `json:"note,omitempty"`
}

// Discover 扫描 roots 下的项目，汇总其构建缓存并读取 git 状态。
// roots 为空时使用规则里声明的 discover_roots 并集。
func Discover(ctx context.Context, reg *rule.Registry, roots []string, minMB int) *Report {
	home, _ := os.UserHomeDir()
	if minMB <= 0 {
		minMB = minProjectMB
	}
	if len(roots) == 0 {
		roots = defaultRoots(reg, home)
	}

	insp := gitstate.NewInspector()
	byRoot := map[string]*Project{}
	seen := map[string]bool{}

	for _, r := range reg.Rules {
		if !r.IsDiscovered() || !r.AppliesToPlatform(runtime.GOOS) {
			continue
		}
		dirs := scan.DiscoverProjectDirs(ctx, roots, r.DiscoverMarker, r.DiscoverSubdir, r.DiscoverDepth)
		for _, dir := range dirs {
			if ctx.Err() != nil {
				break
			}
			if seen[dir] {
				continue
			}
			seen[dir] = true
			size, count := scan.MeasurePath(dir)
			if size <= 0 {
				continue
			}
			root := projectRoot(dir, r.DiscoverSubdir)
			p, ok := byRoot[root]
			if !ok {
				p = &Project{Root: root, Name: filepath.Base(root), Caches: []Cache{}}
				byRoot[root] = p
			}
			p.Caches = append(p.Caches, Cache{
				RuleID: r.ID, RuleName: r.Name, Path: dir, SizeBytes: size, ItemCount: count,
			})
			p.TotalBytes += size
		}
	}

	report := &Report{
		ScannedAt: time.Now().UTC().Format(time.RFC3339),
		Roots:     roots,
		Projects:  []Project{},
		Counts:    map[string]int{},
	}
	minBytes := int64(minMB) << 20
	for _, p := range byRoot {
		if p.TotalBytes < minBytes {
			continue
		}
		sort.Slice(p.Caches, func(i, j int) bool { return p.Caches[i].SizeBytes > p.Caches[j].SizeBytes })
		p.Git = insp.Inspect(p.Root)
		p.Verdict, p.Reason = Verdict(p.Git)
		report.Projects = append(report.Projects, *p)
		report.TotalBytes += p.TotalBytes
		report.Counts[p.Verdict]++
		if p.Verdict == "clean" {
			report.SafeBytes += p.TotalBytes
		}
	}
	sort.Slice(report.Projects, func(i, j int) bool {
		return report.Projects[i].TotalBytes > report.Projects[j].TotalBytes
	})
	if len(report.Projects) == 0 {
		report.Note = "no project caches above the threshold were found; pass --roots or lower --min-mb"
	}
	return report
}

// Verdict 把 git 状态翻译成清理建议。
//
// 语义刻意保守：缓存本身永远可再生，verdict 判断的是「用户是否可能正在
// 依赖这份构建状态」，而不是「删除是否安全」——后者由 core 的风险模型负责。
func Verdict(g gitstate.State) (verdict, reason string) {
	switch {
	case g.Err != "":
		return "blocked", "cannot determine git state: " + g.Err
	case !g.IsRepo:
		return "review", "not a git repository; working-tree state cannot be verified"
	case g.Dirty:
		return "review", g.Reason()
	case g.Ahead > 0:
		return "review", g.Reason()
	case g.IsActive():
		return "review", g.Reason()
	default:
		return "clean", g.Reason()
	}
}

// defaultRoots 汇总规则里声明的发现根目录，按出现顺序去重。
func defaultRoots(reg *rule.Registry, home string) []string {
	seen := map[string]bool{}
	var out []string
	for _, r := range reg.Rules {
		if !r.IsDiscovered() {
			continue
		}
		for _, raw := range r.DiscoverRoots {
			p := expandHome(raw, home)
			if p == "" || seen[p] {
				continue
			}
			seen[p] = true
			out = append(out, p)
		}
	}
	return out
}

// projectRoot 从「项目/子目录」反推项目根。subdir 可能是多级（如 .next/cache）。
func projectRoot(dir, subdir string) string {
	suffix := filepath.FromSlash(subdir)
	if suffix == "" {
		return dir
	}
	if trimmed := strings.TrimSuffix(dir, string(filepath.Separator)+suffix); trimmed != dir {
		return trimmed
	}
	return dir
}

func expandHome(p, home string) string {
	if p == "~" {
		return home
	}
	if strings.HasPrefix(p, "~/") || strings.HasPrefix(p, "~\\") {
		if home == "" {
			return ""
		}
		return filepath.Join(home, p[2:])
	}
	return p
}
