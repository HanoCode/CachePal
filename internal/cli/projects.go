package cli

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/HanoCode/CachePal/internal/core/projects"
)

// cmdProjects 分发项目维度的查询与清理。
//
//	CachePal projects [--roots a,b] [--min-mb 50]        只读报告
//	CachePal projects purge [...] [--yes]                清理报告中的项目缓存
func cmdProjects(args []string) int {
	if len(args) > 0 && args[0] == "purge" {
		return cmdProjectsPurge(args[1:])
	}
	// 只有非 flag 的首参才是子命令；`projects --roots ...` 必须落到报告分支。
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		fmt.Fprintf(os.Stderr, "cachepal projects: 未知子命令 %q（支持 purge）\n", args[0])
		return 3
	}

	fs := flag.NewFlagSet("projects", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	rootsFlag := fs.String("roots", "", "项目搜索根目录，逗号分隔；缺省使用规则里的 discover_roots")
	minMB := fs.Int("min-mb", 0, "只列出缓存总量不小于该值的项目（默认 50）")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	e, err := newEngine()
	if err != nil {
		fmt.Fprintf(os.Stderr, "cachepal: %v\n", err)
		return 4
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	rep := projects.Discover(ctx, e.reg, splitCSV(*rootsFlag), *minMB)
	return emit(rep)
}

func cmdProjectsPurge(args []string) int {
	fs := flag.NewFlagSet("projects purge", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	rootsFlag := fs.String("roots", "", "项目搜索根目录，逗号分隔；缺省使用规则里的 discover_roots")
	onlyFlag := fs.String("only", "", "只清理这些项目根，逗号分隔；缺省清理全部合格项目")
	minMB := fs.Int("min-mb", 0, "只处理缓存总量不小于该值的项目（默认 50）")
	includeReview := fs.Bool("include-review", false, "同时清理 verdict=review 的项目（有未提交/未推送/近期活跃）")
	yes := fs.Bool("yes", false, "真正执行清理；缺省为 dry-run")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	e, err := newEngine()
	if err != nil {
		fmt.Fprintf(os.Stderr, "cachepal: %v\n", err)
		return 4
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	rep := projects.Discover(ctx, e.reg, splitCSV(*rootsFlag), *minMB)
	only := map[string]bool{}
	for _, p := range splitCSV(*onlyFlag) {
		only[p] = true
	}
	// CLI 与 GUI 共用 core 的清理入口，安全过滤只存在一份。
	return emit(projects.Purge(ctx, e.reg, e.executor, rep, only, *includeReview, !*yes))
}
