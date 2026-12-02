package cli

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/HanoCode/CachePal/internal/core/attribution"
	"github.com/HanoCode/CachePal/internal/core/scan"
	"github.com/HanoCode/CachePal/internal/core/space"
)

// cmdAttribution 输出空间归因账本：卷容量 / 已归因 / 可清理 / 未归因。
// 只读；删除仍走 clean。
func cmdAttribution(args []string) int {
	fs := flag.NewFlagSet("attribution", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	scopeFlag := fs.String("scope", "", "扫描范围，盘符或目录，逗号分隔；缺省读取设置")
	home := fs.String("home", "", "以该目录作为用户主目录（测试/CI 用）")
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

	roots := resolveScope(*scopeFlag)
	plan, err := scan.New(e.reg, e.policy, pickHome(*home)).WithScope(roots).Scan(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "cachepal: 扫描失败: %v\n", err)
		return 4
	}

	// 卷由扫描范围推断：有范围时取第一个存在的根，否则取主目录。
	probe := pickHome(*home)
	for _, r := range roots {
		if _, statErr := os.Stat(r); statErr == nil {
			probe = r
			break
		}
	}
	vol, ok := space.Read(probe)
	return emit(attribution.Build(vol, ok, plan.Candidates))
}
