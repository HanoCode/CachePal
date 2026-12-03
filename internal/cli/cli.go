// Package cli 是 CachePal 的无头（headless）入口，AI-first：
//
//   - stdout 只输出一份机器可读的 JSON 文档
//   - 人类可读的诊断信息输出到 stderr
//   - 默认只读；clean 需要 --yes 才真正执行
//   - 每次调用独立，不依赖先前的扫描状态
//
// CLI 与 GUI 共用 core 引擎与 services 的 DTO 契约，是 core 全链路的
// 第二个消费者，保证 core 不被 Wails 绑定层锁死。
package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"time"

	"github.com/HanoCode/CachePal/internal/core/clean"
	coreengine "github.com/HanoCode/CachePal/internal/core/engine"
	"github.com/HanoCode/CachePal/internal/core/guard"
	"github.com/HanoCode/CachePal/internal/core/identity"
	"github.com/HanoCode/CachePal/internal/core/rule"
	"github.com/HanoCode/CachePal/internal/core/safety"
	"github.com/HanoCode/CachePal/internal/core/scan"
	"github.com/HanoCode/CachePal/internal/core/skills"
)

// Version 由构建时设定（-ldflags "-X ...cli.Version=..."）。
var Version = "dev"

// Main 分发一次 CLI 调用，返回进程退出码。与 main() 分离以便测试驱动。
func Main(args []string) int {
	if len(args) == 0 {
		return usage()
	}
	switch args[0] {
	case "scan":
		return cmdScan(args[1:])
	case "clean":
		return cmdClean(args[1:])
	case "plan":
		return cmdPlan(args[1:])
	case "history":
		return cmdHistory(args[1:])
	case "undo":
		return cmdUndo(args[1:])
	case "skills":
		return cmdSkills(args[1:])
	case "large-files":
		return cmdLargeFiles(args[1:])
	case "dupes":
		return cmdDupes(args[1:])
	case "schema":
		return cmdSchema()
	case "mcp":
		return cmdMCP(args[1:])
	case "projects":
		return cmdProjects(args[1:])
	case "attribution":
		return cmdAttribution(args[1:])
	case "rules":
		return cmdRules(args[1:])
	case "version":
		fmt.Println("CachePal " + Version)
		return 0
	case "help", "-h", "--help":
		return usage()
	default:
		fmt.Fprintf(os.Stderr, "cachepal: unknown command %q\n", args[0])
		return 3
	}
}

func usage() int {
	fmt.Fprint(os.Stderr, `CachePal — AI agent cache cleaner (headless CLI)

Usage:
  cachepal scan [--scope 盘符或目录,...]  只读扫描，输出候选 JSON（范围缺省读取设置）
  cachepal plan [--scope 盘符或目录,...]  输出执行计划 JSON（只读，供 clean 前决策）
  cachepal clean --ids a,b --yes  清理指定规则（--yes 才真正执行）
  cachepal history                输出历次扫描摘要与待恢复清理任务（JSON）
  cachepal undo <task-id> [--yes]  撤销一次崩溃中断的清理（缺省 dry-run）
  cachepal skills list [--dirs a,b]  列出各 AI 工具技能目录中的技能（只读）
  cachepal skills trash --paths p1,p2 --yes  把技能移入系统回收站（--yes 才真正执行）
  cachepal large-files [--roots a,b] [--min-mb 100]  只读扫描大文件（≥50MB 硬下限）
  cachepal dupes [--roots a,b] [--min-kb 200]  只读检测重复文件（两段哈希，只报告不删除）
  cachepal mcp                    在 stdio 上运行 MCP server（供 AI agent 调用）
  cachepal mcp config [--client claude|codex|cursor|all]  打印客户端接入配置（不写文件）
                                                           删除能力需先在 GUI「AI 接入」中授权
  cachepal projects [--roots a,b] [--min-mb 50]  按项目汇总构建缓存，附 git 状态（只读）
  cachepal projects purge [--only p1,p2] [--include-review] [--yes]  清理合格项目的缓存
  cachepal attribution [--scope a,b]  空间归因账本：已用 / 可清理 / 受保护 / 未归因（只读）
  cachepal rules list [--risk safe] [--category agent]  列出规则目录（只读）
  cachepal rules lint [--strict]  规则体检：路径失效 / 无可执行目标 / 结构问题（只读）
  cachepal rules stats [--top N]  本地规则命中率（只读，来自 GUI 扫描统计）
  cachepal schema                 输出命令面 schema
  cachepal version

stdout 永远只有一份 JSON；诊断信息走 stderr。
`)
	return 0
}

// engine 组装一次性的 core 引擎（policy + trash + guard），供各命令共用。
type engine struct {
	reg      *rule.Registry
	policy   *safety.Policy
	executor clean.Executor
	guard    *guard.Guard
}

func newEngine() (*engine, error) {
	// 装配逻辑下沉到 core/engine，供 CLI / MCP 等无头入口共用同一套闸门链。
	e, err := coreengine.New("")
	if err != nil {
		return nil, err
	}
	return &engine{
		reg:      e.Reg,
		policy:   e.Policy,
		executor: e.Executor,
		guard:    e.Guard,
	}, nil
}

// emit 把文档写到 stdout；编码失败走 stderr 并返回非零码。
func emit(v any) int {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		fmt.Fprintf(os.Stderr, "cachepal: 编码输出失败: %v\n", err)
		return 4
	}
	return 0
}

type scanOutput struct {
	// Scope 是本次实际使用的扫描范围（空 = 全盘）。
	Scope      []string         `json:"scope"`
	ScannedAt  string           `json:"scannedAt"`
	Candidates []scan.Candidate `json:"candidates"`
	TotalBytes int64            `json:"totalBytes"`
}

func cmdScan(args []string) int {
	fs := flag.NewFlagSet("scan", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	home := fs.String("home", "", "以该目录作为用户主目录（测试/CI 用）")
	scopeFlag := fs.String("scope", "", "扫描范围，盘符或目录，逗号分隔；缺省读取设置，设置也为空则全盘")
	sizeGt := fs.String("size-gt", "", "只显示大于 N MB 的候选（如 100）")
	sizeLt := fs.String("size-lt", "", "只显示小于 N MB 的候选（如 500）")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "cachepal scan: 未知参数 %q\n", fs.Arg(0))
		return 2
	}
	minMB, err := parseSizeFlag("size-gt", *sizeGt)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	maxMB, err := parseSizeFlag("size-lt", *sizeLt)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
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
	plan, err := scan.New(e.reg, e.policy, pickHome(*home)).WithScope(roots).WithSizeRange(minMB, maxMB).Scan(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "cachepal: 扫描失败: %v\n", err)
		return 4
	}
	return emit(scanOutput{
		Scope:      roots,
		ScannedAt:  time.Now().UTC().Format(time.RFC3339),
		Candidates: plan.Candidates,
		TotalBytes: plan.TotalBytes,
	})
}

type cleanOutput struct {
	DryRun  bool           `json:"dryRun"`
	Results []clean.Result `json:"results"`
	// Reclaimed 是实际移入回收站的字节数（dry-run 时为 0）。
	Reclaimed int64 `json:"reclaimed"`
}

func cmdClean(args []string) int {
	fs := flag.NewFlagSet("clean", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	ids := fs.String("ids", "", "逗号分隔的规则 id（必填）")
	yes := fs.Bool("yes", false, "真正执行清理；缺省为 dry-run")
	confirmMeasure := fs.Bool("confirm-measure", false, "确认清理模型权重/共享缓存（measure_only）；未指定时该类项被跳过")
	home := fs.String("home", "", "以该目录作为用户主目录（测试/CI 用）")
	scopeFlag := fs.String("scope", "", "扫描范围，盘符或目录，逗号分隔；缺省读取设置，设置也为空则全盘")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *ids == "" {
		fmt.Fprintln(os.Stderr, "cachepal clean: 需要 --ids")
		return 2
	}

	e, err := newEngine()
	if err != nil {
		fmt.Fprintf(os.Stderr, "cachepal: %v\n", err)
		return 4
	}

	// 每次调用独立：先扫描再按 id 挑选，不依赖先前状态。
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	roots := resolveScope(*scopeFlag)
	plan, err := scan.New(e.reg, e.policy, pickHome(*home)).WithScope(roots).Scan(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "cachepal: 扫描失败: %v\n", err)
		return 4
	}
	want := map[string]bool{}
	for _, id := range splitCSV(*ids) {
		want[id] = true
	}
	var cands []scan.Candidate
	for _, c := range plan.Candidates {
		if want[c.RuleID] {
			c.ConfirmedMeasureOnly = *confirmMeasure
			cands = append(cands, c)
		}
	}
	if len(cands) == 0 {
		fmt.Fprintf(os.Stderr, "cachepal clean: 没有匹配的候选（--ids 拼写错误或该项不可清理）\n")
		return 5
	}

	results := e.executor.Execute(ctx, cands, !*yes, clean.MethodTrash)
	var reclaimed int64
	for _, r := range results {
		for _, m := range r.Moved {
			reclaimed += m.Size
		}
	}
	return emit(cleanOutput{DryRun: !*yes, Results: results, Reclaimed: reclaimed})
}

func cmdSchema() int {
	return emit(map[string]any{
		"version": Version,
		"commands": []map[string]any{
			{"name": "scan", "args": []string{"--scope <盘符或目录，逗号分隔>", "--size-gt <MB>", "--size-lt <MB>"}, "desc": "只读扫描，输出候选 JSON；范围缺省读取设置；size 参数按大小筛选"},
			{"name": "plan", "args": []string{"--scope <盘符或目录，逗号分隔>", "--home <目录>"}, "desc": "输出执行计划 JSON（带 selected/selectable 与路径明细）；只读，永不删除；供 clean --ids 前决策"},
			{"name": "clean", "args": []string{"--ids <a,b>", "--yes", "--confirm-measure", "--scope <盘符或目录，逗号分隔>"}, "desc": "清理指定规则；缺省 dry-run；measure_only 需 --confirm-measure 二次确认；范围缺省读取设置"},
			{"name": "history", "args": []string{}, "desc": "输出跨进程持久化的运行事实：历次扫描摘要 + 待恢复清理任务（崩溃恢复台账）"},
			{"name": "undo", "args": []string{"<task-id>", "--yes"}, "desc": "撤销一次清理（从崩溃恢复台账还原回收站条目）；缺省 dry-run；删除路径唯一，复用 Executor.Undo"},
			{"name": "skills list", "args": []string{"--dirs <目录，逗号分隔>", "--home <目录>"}, "desc": "列出各 AI 工具技能目录中的技能；--dirs 缺省读取设置"},
			{"name": "skills trash", "args": []string{"--paths <路径，逗号分隔>", "--yes"}, "desc": "把技能移入系统回收站；缺省 dry-run；只接受技能清单中的条目"},
			{"name": "large-files", "args": []string{"--roots <目录，逗号分隔>", "--min-mb <MB>", "--limit <条数>"}, "desc": "只读扫描大文件（遍历保留 ≥50MB 候选，阈值重过滤不重扫）；范围缺省读取设置 largeFilesRoots"},
			{"name": "dupes", "args": []string{"--roots <目录，逗号分隔>", "--min-kb <KB>"}, "desc": "只读检测重复文件（大小分组→硬链接去重→采样→全量 sha256，按保留一份可释放量排序）；范围缺省读取设置 duplicateFilesRoots"},
			{"name": "mcp", "args": []string{}, "desc": "在 stdio 上运行 MCP server；暴露 scan/plan/explain/clean/rules/history 等工具。clean 需要 GUI「AI 接入」中的删除授权 + planToken，敏感/模型项永不由 MCP 删除"},
			{"name": "mcp config", "args": []string{"--client <claude|codex|cursor|all>"}, "desc": "打印 MCP 客户端接入配置片段（只读，不修改用户配置文件）"},
			{"name": "projects", "args": []string{"--roots <目录，逗号分隔>", "--min-mb <MB>"}, "desc": "按项目汇总构建缓存并附 git 状态（dirty/未推送/闲置天数），verdict 为 clean|review|blocked；只读"},
			{"name": "projects purge", "args": []string{"--roots <目录，逗号分隔>", "--only <项目根，逗号分隔>", "--include-review", "--yes"}, "desc": "清理 verdict=clean 的项目缓存；缺省 dry-run；--include-review 才处理有未提交/未推送/近期活跃的项目；verdict=blocked 永不清"},
			{"name": "attribution", "args": []string{"--scope <盘符或目录，逗号分隔>"}, "desc": "空间归因账本：卷总量/已用/可用，已归因（含不可清理项）、可清理、未归因与覆盖率；只读"},
			{"name": "rules list", "args": []string{"--risk <等级>", "--category <大类>", "--all"}, "desc": "列出内置规则（id/风险/类型/分类/是否可再生），默认只列当前平台适用项"},
			{"name": "rules lint", "args": []string{"--home <目录>", "--strict"}, "desc": "规则体检：路径字面前缀是否存在、是否有可执行目标、重复 id/缺 impact/exclude 覆盖全部；--strict 在存在 error 时返回 6"},
			{"name": "rules stats", "args": []string{"--top <N>", "--all"}, "desc": "读取本地累计规则命中率（scans/hits/hitRate/bytes/lastHitAt），不触发扫描"},
			{"name": "schema", "args": []string{}, "desc": "输出本 schema"},
		},
	})
}

// skillsTrashOutput 是 skills trash 的 JSON 输出。
type skillsTrashOutput struct {
	DryRun    bool                 `json:"dryRun"`
	Results   []clean.Result       `json:"results"`
	Reclaimed int64                `json:"reclaimed"`
	Skipped   []skillsTrashSkipped `json:"skipped"`
}

// skillsTrashSkipped 是清单外路径的拒绝记录。
type skillsTrashSkipped struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// cmdSkills 分发 skills 子命令（list / trash）。
// 删除复用与 GUI 相同的闸门链：清单校验 → safety → identity 复检 → 回收站。
func cmdSkills(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "cachepal skills: 需要 list 或 trash 子命令")
		return 2
	}
	switch args[0] {
	case "list":
		return cmdSkillsList(args[1:])
	case "trash":
		return cmdSkillsTrash(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "cachepal skills: unknown subcommand %q\n", args[0])
		return 3
	}
}

// cmdSkillsList 只读列出技能清单。
func cmdSkillsList(args []string) int {
	fs := flag.NewFlagSet("skills list", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	dirsFlag := fs.String("dirs", "", "技能目录，逗号分隔；缺省读取 GUI 设置的 skillDirs")
	home := fs.String("home", "", "以该目录作为用户主目录（测试/CI 用）")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	dirs := splitCSV(*dirsFlag)
	if len(dirs) == 0 {
		dirs = loadSettingsSkillDirs()
	}
	sum, err := skills.Scanner{Dirs: dirs, Home: pickHome(*home)}.Scan()
	if err != nil {
		fmt.Fprintf(os.Stderr, "cachepal skills list: %v\n", err)
		return 4
	}
	return emit(sum)
}

// cmdSkillsTrash 把清单中的技能移入系统回收站；缺省 dry-run，--yes 才真正执行。
func cmdSkillsTrash(args []string) int {
	fs := flag.NewFlagSet("skills trash", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	pathsFlag := fs.String("paths", "", "技能条目绝对路径，逗号分隔（必填）")
	yes := fs.Bool("yes", false, "真正执行移除；缺省为 dry-run")
	home := fs.String("home", "", "以该目录作为用户主目录（测试/CI 用）")
	dirsFlag := fs.String("dirs", "", "技能目录，逗号分隔；缺省读取 GUI 设置的 skillDirs")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *pathsFlag == "" {
		fmt.Fprintln(os.Stderr, "cachepal skills trash: 需要 --paths")
		return 2
	}
	paths := splitCSV(*pathsFlag)

	// 重建清单作为信任边界：只接受已知技能根目录的直接子项。
	dirs := splitCSV(*dirsFlag)
	if len(dirs) == 0 {
		dirs = loadSettingsSkillDirs()
	}
	sum, err := skills.Scanner{Dirs: dirs, Home: pickHome(*home)}.Scan()
	if err != nil {
		fmt.Fprintf(os.Stderr, "cachepal skills trash: %v\n", err)
		return 4
	}
	valid := map[string]skills.Info{}
	for _, si := range sum.Skills {
		valid[si.Path] = si
	}

	e, err := newEngine()
	if err != nil {
		fmt.Fprintf(os.Stderr, "cachepal: %v\n", err)
		return 4
	}
	ctx := context.Background()

	out := skillsTrashOutput{DryRun: !*yes, Skipped: []skillsTrashSkipped{}}
	var cands []scan.Candidate
	for _, p := range paths {
		si, ok := valid[p]
		if !ok {
			out.Skipped = append(out.Skipped, skillsTrashSkipped{Path: p, Reason: "不是已识别的技能条目"})
			continue
		}
		snap := identity.Capture(si.Path)
		cands = append(cands, scan.Candidate{
			RuleID:      "skill:" + si.DirName,
			Name:        si.Name,
			Risk:        rule.RiskConfirm,
			Kind:        rule.KindSkill,
			Category:    "agent",
			Paths:       []string{si.Path},
			SizeBytes:   si.SizeBytes,
			ItemCount:   si.FileCount,
			Regenerable: true,
			Impact:      "技能本体。移除后相应工具不再加载该技能；可从回收站还原",
			Identity:    []identity.FileIdentity{snap},
		})
	}
	if len(cands) == 0 {
		if code := emit(out); code != 0 {
			return code
		}
		return 5
	}

	results := e.executor.Execute(ctx, cands, !*yes, clean.MethodTrash)
	out.Results = results
	allRejected := true
	failed := false
	for _, r := range results {
		for _, m := range r.Moved {
			out.Reclaimed += m.Size
		}
		if r.Err != nil {
			failed = true
		}
		if len(r.Moved) > 0 {
			allRejected = false
		}
	}
	if code := emit(out); code != 0 {
		return code
	}
	if failed {
		return 4
	}
	if allRejected {
		return 5
	}
	return 0
}

// pickHome 返回 CLI 指定的主目录；未指定时用真实 home。
func pickHome(flagVal string) string {
	if flagVal != "" {
		return flagVal
	}
	h, _ := os.UserHomeDir()
	return h
}

// resolveScope 决定本次扫描范围：--scope 显式指定时优先；否则读取 GUI 设置里的 scanRoots；都为空则全盘。
func resolveScope(flagVal string) []string {
	if roots := splitCSV(flagVal); len(roots) > 0 {
		return roots
	}
	return loadSettingsScope()
}

// loadSettingsScope 从 GUI 设置文件读取 scanRoots。CLI 不依赖 services 包（它绑定 Wails），
// 因此这里只解析同一个 JSON 字段；路径与 services.ServiceStartup 保持一致。文件缺失或损坏时视为全盘。
func loadSettingsScope() []string {
	var path string
	if cfgDir, err := os.UserConfigDir(); err == nil {
		path = filepath.Join(cfgDir, "CachePal", "settings.json")
	} else if home, herr := os.UserHomeDir(); herr == nil {
		path = filepath.Join(home, ".cachepal", "settings.json")
	} else {
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var st struct {
		ScanRoots []string `json:"scanRoots"`
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil
	}
	return st.ScanRoots
}

// loadSettingsSkillDirs 从 GUI 设置文件读取 skillDirs；缺省返回内置默认列表。
// 与 loadSettingsScope 同样只解析 JSON 字段，不依赖 services 包。
func loadSettingsSkillDirs() []string {
	var path string
	if cfgDir, err := os.UserConfigDir(); err == nil {
		path = filepath.Join(cfgDir, "CachePal", "settings.json")
	} else if home, herr := os.UserHomeDir(); herr == nil {
		path = filepath.Join(home, ".cachepal", "settings.json")
	} else {
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var st struct {
		SkillDirs []string `json:"skillDirs"`
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil
	}
	if len(st.SkillDirs) == 0 {
		return []string{"~/.agents/skills", "~/.claude/skills", "~/.codex/skills", "~/.config/opencode/skills", "~/.workbuddy/skills"}
	}
	return st.SkillDirs
}

// parseSizeFlag parses a MB size flag; empty means unbounded (0).
func parseSizeFlag(name, raw string) (int, error) {
	if raw == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("cachepal scan: --%s 需要非负整数（MB），得到 %q", name, raw)
	}
	return n, nil
}

func splitCSV(s string) []string {
	var out []string
	cur := ""
	for _, r := range s {
		if r == ',' {
			if cur != "" {
				out = append(out, cur)
			}
			cur = ""
			continue
		}
		cur += string(r)
	}
	if cur != "" {
		out = append(out, cur)
	}
	return out
}

// ---------- plan / history / undo ----------

// planOutput 是 plan 命令的 JSON 输出：与 scan 相同的候选信息，但定位为
// 「执行前预览」——供脚本在 clean --yes 前确认将要发生什么。
type planOutput struct {
	Scope     []string         `json:"scope"`
	ScannedAt string           `json:"scannedAt"`
	Plan      []planItemOutput `json:"plan"`
	// TotalBytes 是默认勾选候选的体积合计（与 scan 的口径一致）。
	TotalBytes int64 `json:"totalBytes"`
	// TotalAllBytes 是全部候选（含未默认勾选）的体积合计，供脚本评估上限。
	TotalAllBytes int64 `json:"totalAllBytes"`
	// TotalSelected 是默认勾选的候选数。
	TotalSelected int `json:"totalSelected"`
}

// planItemOutput 是计划中的一条：只保留决策所需的最小字段
// （规则、风险、默认勾选、大小、路径），不含解释文案。
type planItemOutput struct {
	RuleID     string   `json:"ruleId"`
	Name       string   `json:"name"`
	Risk       string   `json:"risk"`
	Kind       string   `json:"kind"`
	Selected   bool     `json:"selected"`
	Selectable bool     `json:"selectable"`
	SizeBytes  int64    `json:"sizeBytes"`
	ItemCount  int      `json:"itemCount"`
	Paths      []string `json:"paths"`
}

// cmdPlan 输出执行计划（只读，永不删除）。与 scan 的区别：plan 是给
// 「自动化管线」用的决策视图 —— 带 selected/selectable 与路径明细，
// 供脚本或 AI 决定下一步 clean --ids 传什么；scan 面向人类排查。
func cmdPlan(args []string) int {
	fs := flag.NewFlagSet("plan", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	home := fs.String("home", "", "以该目录作为用户主目录（测试/CI 用）")
	scopeFlag := fs.String("scope", "", "扫描范围，盘符或目录，逗号分隔；缺省读取设置，设置也为空则全盘")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "cachepal plan: 未知参数 %q\n", fs.Arg(0))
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

	items := make([]planItemOutput, 0, len(plan.Candidates))
	for _, c := range plan.Candidates {
		items = append(items, planItemOutput{
			RuleID:     c.RuleID,
			Name:       c.Name,
			Risk:       string(c.Risk),
			Kind:       string(c.Kind),
			Selected:   c.Selected,
			Selectable: c.Selectable(),
			SizeBytes:  c.SizeBytes,
			ItemCount:  c.ItemCount,
			Paths:      c.Paths,
		})
	}
	var totalAll int64
	for _, c := range plan.Candidates {
		totalAll += c.SizeBytes
	}
	return emit(planOutput{
		Scope:         roots,
		ScannedAt:     time.Now().UTC().Format(time.RFC3339),
		Plan:          items,
		TotalBytes:    plan.TotalBytes,
		TotalAllBytes: totalAll,
		TotalSelected: plan.TotalSelected,
	})
}

// historyOutput 是 history 命令的 JSON 输出。清理运行历史只存在于 GUI 进程
// 内存中（跨进程不可读），这里输出两份跨进程持久化的事实：
//  1. scan-history.json —— 历次扫描摘要（GUI 与 CLI 共享）
//  2. journals/*.json 中仍在运行中的台账 —— 崩溃后待恢复的清理任务
type historyOutput struct {
	Scans   []historyScanOutput  `json:"scans"`
	Pending []historyPendingItem `json:"pending"`
}

// historyScanOutput 是一次已完成扫描的摘要。
type historyScanOutput struct {
	StartedAt        string `json:"startedAt"`
	DurationMs       int64  `json:"durationMs"`
	SourceCount      int    `json:"sourceCount"`
	ItemCount        int    `json:"itemCount"`
	ReclaimableBytes int64  `json:"reclaimableBytes"`
}

// historyPendingItem 是一次待恢复清理的预览（崩溃恢复台账）。
type historyPendingItem struct {
	TaskID         string `json:"taskId"`
	StartedAt      string `json:"startedAt"`
	Method         string `json:"method"`
	MovedCount     int    `json:"movedCount"`
	UncertainCount int    `json:"uncertainCount"`
	TotalCount     int    `json:"totalCount"`
}

// journalDir 返回崩溃恢复台账目录。必须与 services.cleanJournalDir 完全一致
// （homeDir 基准的 ~/.cachepal/journals，不走 UserConfigDir）——GUI 写、CLI 读，
// 两个目录会让崩溃恢复在 CLI 侧永远看不到 GUI 留下的台账。
func journalDir() string {
	home, _ := os.UserHomeDir()
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".cachepal", "journals")
}

// scanHistoryFile 是持久化扫描历史文件名（与 services 层同名常量保持一致）。
const scanHistoryFile = "scan-history.json"

// scanHistoryPath 解析扫描历史文件路径，与 services 层 scanHistoryPath 同序：
// 先 UserConfigDir，再 ~/.cachepal。GUI 与 CLI 必须读同一份文件。
func scanHistoryPath() string {
	if cfgDir, err := os.UserConfigDir(); err == nil && cfgDir != "" {
		return filepath.Join(cfgDir, "CachePal", scanHistoryFile)
	}
	home, _ := os.UserHomeDir()
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".cachepal", scanHistoryFile)
}

// loadScanHistoryFile 读取持久化扫描历史。文件不存在或损坏时返回空（只读事实）。
func loadScanHistoryFile() []historyScanOutput {
	// 无文件或损坏时返回空数组（而非 null）：JSON 消费方按数组遍历，null 会崩。
	out := make([]historyScanOutput, 0)
	raw, err := os.ReadFile(scanHistoryPath())
	if err != nil {
		return out
	}
	// 直接复用 services 层的 DTO 结构（字段与 GUI 完全一致）。
	var list []struct {
		StartedAt        string `json:"startedAt"`
		DurationMs       int64  `json:"durationMs"`
		SourceCount      int    `json:"sourceCount"`
		ItemCount        int    `json:"itemCount"`
		ReclaimableBytes int64  `json:"reclaimableBytes"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return out
	}
	for _, e := range list {
		out = append(out, historyScanOutput{
			StartedAt:        e.StartedAt,
			DurationMs:       e.DurationMs,
			SourceCount:      e.SourceCount,
			ItemCount:        e.ItemCount,
			ReclaimableBytes: e.ReclaimableBytes,
		})
	}
	return out
}

// listPendingJournals 扫描台账目录中仍在运行中的台账（按开始时间升序）。
// 与 services.listPendingJournals 同语义，但独立实现——CLI 不依赖 Wails 服务层。
func listPendingJournals() []*clean.Journal {
	dir := journalDir()
	if dir == "" {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var pending []*clean.Journal
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".json" {
			continue
		}
		j, err := clean.LoadJournal(filepath.Join(dir, e.Name()))
		if err != nil || j == nil || j.Status != clean.JournalRunning {
			continue
		}
		pending = append(pending, j)
	}
	sort.Slice(pending, func(i, k int) bool {
		return pending[i].StartedAt < pending[k].StartedAt
	})
	return pending
}

func cmdHistory(args []string) int {
	fs := flag.NewFlagSet("history", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "cachepal history: 未知参数 %q\n", fs.Arg(0))
		return 2
	}

	out := historyOutput{
		Scans:   loadScanHistoryFile(),
		Pending: []historyPendingItem{},
	}
	for _, j := range listPendingJournals() {
		out.Pending = append(out.Pending, historyPendingItem{
			TaskID:         j.TaskID,
			StartedAt:      j.StartedAt,
			Method:         j.Method,
			MovedCount:     len(j.MovedEntries()),
			UncertainCount: j.UncertainEntries(),
			TotalCount:     len(j.Entries),
		})
	}
	return emit(out)
}

// undoOutput 是 undo 命令的 JSON 输出。
type undoOutput struct {
	TaskID  string `json:"taskId"`
	Success bool   `json:"success"`
	// Restored / Missing / Failed 来自 Executor.Undo 的报告。
	Restored int `json:"restored"`
	Missing  int `json:"missing"`
	Failed   int `json:"failed"`
	// UncertainCount 是「执行意图已登记但没有移动结果」的项数，需要用户自行核对回收站。
	UncertainCount int    `json:"uncertainCount,omitempty"`
	Note           string `json:"note,omitempty"`
}

// cmdUndo 撤销一次清理。task-id 来自 plan/history 的 pending 列表（崩溃恢复台账），
// 或 GUI 历史中展示的任务 ID。恢复只走 Executor.Undo（删除路径唯一原则）：
// 把台账中已移入回收站的条目还原到原位置；永久删除项记为 Missing，不做补救。
//
// 与 GUI 的 RecoverPending 相同语义，但只处理指定 taskID，不批量。
func cmdUndo(args []string) int {
	// task-id 可能出现在 flags 之前（cachepal undo <id> --yes）；标准库 flag
	// 在首个位置参数处停止解析，因此先手提 --home/--yes，其余交给 fs 校验。
	var homeFlag string
	var yesFlag bool
	var positional []string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--home":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "cachepal undo: --home 需要目录参数")
				return 2
			}
			homeFlag = args[i+1]
			i++
		case "--yes":
			yesFlag = true
		default:
			positional = append(positional, args[i])
		}
	}
	fs := flag.NewFlagSet("undo", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	home := fs.String("home", "", "以该目录作为用户主目录（测试/CI 用）")
	yes := fs.Bool("yes", false, "真正执行撤销；缺省为 dry-run（只预览将恢复什么）")
	if err := fs.Parse(nil); err != nil {
		return 2
	}
	*home = homeFlag
	*yes = yesFlag
	if len(positional) != 1 {
		fmt.Fprintln(os.Stderr, "cachepal undo: 需要 <task-id> 参数")
		return 2
	}
	taskID := positional[0]

	// 读取台账（按 --home 覆盖定位；目录约定与 services.cleanJournalDir 一致）。
	dir := journalDir()
	if *home != "" {
		dir = filepath.Join(*home, ".cachepal", "journals")
	}
	j, err := clean.LoadJournal(filepath.Join(dir, taskID+".json"))
	if err != nil || j == nil {
		fmt.Fprintf(os.Stderr, "cachepal undo: 任务 %q 不存在或台账损坏\n", taskID)
		return 4
	}

	moved := j.MovedEntries()
	uncertain := j.UncertainEntries()
	out := undoOutput{
		TaskID:         taskID,
		UncertainCount: uncertain,
	}
	if len(moved) == 0 {
		out.Note = "台账中没有已移入回收站的条目，无需恢复"
		// 空台账直接清理掉，避免永远留在 pending 列表。
		if *yes {
			_ = clean.DiscardJournal(filepath.Join(dir, taskID+".json"))
		}
		return emit(out)
	}

	if !*yes {
		out.Note = fmt.Sprintf("dry-run：将恢复 %d 个条目（加 --yes 执行）", len(moved))
		return emit(out)
	}

	e, err := newEngine()
	if err != nil {
		fmt.Fprintf(os.Stderr, "cachepal: %v\n", err)
		return 4
	}
	rep := e.executor.Undo([]clean.Result{{Moved: moved}})
	out.Restored = len(rep.Restored)
	out.Missing = len(rep.Missing)
	out.Failed = len(rep.Failed)
	// 台账中存在移动记录但全部 Missing，说明无法从回收站恢复，不算成功。
	out.Success = out.Failed == 0 && out.Missing == 0 && out.Restored > 0

	// 与 GUI 同语义：恢复后清除台账。失败项保留台账供再次尝试。
	if out.Success {
		_ = clean.DiscardJournal(filepath.Join(dir, taskID+".json"))
	} else {
		out.Note = "部分条目恢复失败或回收站条目已丢失，台账保留以供核对"
	}
	if code := emit(out); code != 0 {
		return code
	}
	if !out.Success {
		return 4
	}
	return 0
}
