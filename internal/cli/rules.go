package cli

import (
	"flag"
	"fmt"
	"os"
	"runtime"
	"sort"
	"strings"

	"github.com/HanoCode/CachePal/internal/core/rulelint"
	"github.com/HanoCode/CachePal/internal/core/rulestats"
)

// cmdRules 分发规则相关子命令：list（目录）/ lint（体检）/ stats（命中率）。
func cmdRules(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "cachepal rules: 需要 list、lint 或 stats 子命令")
		return 2
	}
	switch args[0] {
	case "list":
		return cmdRulesList(args[1:])
	case "lint":
		return cmdRulesLint(args[1:])
	case "stats":
		return cmdRulesStats(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "cachepal rules: 未知子命令 %q\n", args[0])
		return 3
	}
}

type ruleListItem struct {
	RuleID      string   `json:"ruleId"`
	Name        string   `json:"name"`
	Risk        string   `json:"risk"`
	Kind        string   `json:"kind"`
	Category    string   `json:"category"`
	Regenerable bool     `json:"regenerable"`
	Platforms   []string `json:"platforms,omitempty"`
	Impact      string   `json:"impact,omitempty"`
}

type rulesListOutput struct {
	Goos   string         `json:"goos"`
	Total  int            `json:"total"`
	Counts map[string]int `json:"countsByRisk"`
	Rules  []ruleListItem `json:"rules"`
}

func cmdRulesList(args []string) int {
	fs := flag.NewFlagSet("rules list", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	risk := fs.String("risk", "", "只列出指定风险等级（safe|confirm|regret|sensitive|measure_only|protected|unknown）")
	category := fs.String("category", "", "只列出指定归属大类（agent|devenv|devtool|browser|system）")
	allPlatforms := fs.Bool("all", false, "包含当前平台不适用的规则")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	e, err := newEngine()
	if err != nil {
		fmt.Fprintf(os.Stderr, "cachepal: %v\n", err)
		return 4
	}

	out := rulesListOutput{
		Goos:   runtime.GOOS,
		Counts: map[string]int{},
		Rules:  []ruleListItem{},
	}
	wantRisk := strings.ToLower(strings.TrimSpace(*risk))
	wantCat := strings.ToLower(strings.TrimSpace(*category))
	for _, r := range e.reg.Rules {
		out.Counts[string(r.Risk)]++
		if !*allPlatforms && !r.AppliesToPlatform(runtime.GOOS) {
			continue
		}
		if wantRisk != "" && string(r.Risk) != wantRisk {
			continue
		}
		if wantCat != "" && r.EffectiveCategory() != wantCat {
			continue
		}
		out.Rules = append(out.Rules, ruleListItem{
			RuleID: r.ID, Name: r.Name, Risk: string(r.Risk), Kind: string(r.EffectiveKind()),
			Category: r.EffectiveCategory(), Regenerable: r.Regenerable,
			Platforms: r.Platforms, Impact: r.Impact,
		})
	}
	sort.Slice(out.Rules, func(i, j int) bool { return out.Rules[i].RuleID < out.Rules[j].RuleID })
	out.Total = len(out.Rules)
	return emit(out)
}

// cmdRulesLint 对内置规则做静态体检：路径是否还存在、是否有可执行目标、
// 结构性问题（重复 id / 缺 impact / exclude 覆盖全部）。只读，不删除。
// cmdRulesStats 展示本地累计的规则命中率。只读；数据来自 GUI 扫描写入的
// rule-stats.json，CLI/MCP 的临时扫描不会污染分母。
func cmdRulesStats(args []string) int {
	fs := flag.NewFlagSet("rules stats", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	top := fs.Int("top", 20, "只显示排名前 N 条（0 = 不截断）")
	all := fs.Bool("all", false, "显示全部规则，忽略 --top")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	rep := rulestats.Load()
	rows := append([]rulestats.RuleStat(nil), rep.Rules...)
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].HitRate != rows[j].HitRate {
			return rows[i].HitRate > rows[j].HitRate
		}
		if rows[i].Hits != rows[j].Hits {
			return rows[i].Hits > rows[j].Hits
		}
		return rows[i].Bytes > rows[j].Bytes
	})
	if !*all && *top > 0 && len(rows) > *top {
		rows = rows[:*top]
	}
	return emit(struct {
		GeneratedAt string               `json:"generatedAt,omitempty"`
		TotalScans  int                  `json:"totalScans"`
		Rules       []rulestats.RuleStat `json:"rules"`
	}{
		GeneratedAt: rep.GeneratedAt,
		TotalScans:  rep.TotalScans,
		Rules:       rows,
	})
}

func cmdRulesLint(args []string) int {
	fs := flag.NewFlagSet("rules lint", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	home := fs.String("home", "", "以该目录作为用户主目录（测试/CI 用）")
	strict := fs.Bool("strict", false, "存在 error 级问题时返回非零退出码（适合 CI）")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	e, err := newEngine()
	if err != nil {
		fmt.Fprintf(os.Stderr, "cachepal: %v\n", err)
		return 4
	}
	res := rulelint.Run(e.reg, pickHome(*home), runtime.GOOS)
	code := emit(res)
	if code != 0 {
		return code
	}
	if *strict && res.Counts[rulelint.SeverityError] > 0 {
		return 6
	}
	return 0
}
