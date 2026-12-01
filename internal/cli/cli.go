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
	"strconv"
	"time"

	"github.com/HanoCode/CachePal/internal/core/clean"
	"github.com/HanoCode/CachePal/internal/core/guard"
	"github.com/HanoCode/CachePal/internal/core/identity"
	"github.com/HanoCode/CachePal/internal/core/rule"
	"github.com/HanoCode/CachePal/internal/core/safety"
	"github.com/HanoCode/CachePal/internal/core/scan"
	"github.com/HanoCode/CachePal/internal/core/skills"
	"github.com/HanoCode/CachePal/internal/core/trash"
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
	case "skills":
		return cmdSkills(args[1:])
	case "schema":
		return cmdSchema()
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
  cachepal clean --ids a,b --yes  清理指定规则（--yes 才真正执行）
  cachepal skills list [--dirs a,b]  列出各 AI 工具技能目录中的技能（只读）
  cachepal skills trash --paths p1,p2 --yes  把技能移入系统回收站（--yes 才真正执行）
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
	reg, err := rule.LoadBuiltin()
	if err != nil {
		return nil, fmt.Errorf("加载内置规则: %w", err)
	}
	home, _ := os.UserHomeDir()
	policy := safety.NewPolicy(home, reg.Protected, nil, nil, false)
	g := guard.New(guard.Config{})
	return &engine{
		reg:      reg,
		policy:   policy,
		executor: clean.NewLocalWithVetoer(policy, trash.New(), g),
		guard:    g,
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
			{"name": "clean", "args": []string{"--ids <a,b>", "--yes", "--confirm-measure", "--scope <盘符或目录，逗号分隔>"}, "desc": "清理指定规则；缺省 dry-run；measure_only 需 --confirm-measure 二次确认；范围缺省读取设置"},
			{"name": "skills list", "args": []string{"--dirs <目录，逗号分隔>", "--home <目录>"}, "desc": "列出各 AI 工具技能目录中的技能；--dirs 缺省读取设置"},
			{"name": "skills trash", "args": []string{"--paths <路径，逗号分隔>", "--yes"}, "desc": "把技能移入系统回收站；缺省 dry-run；只接受技能清单中的条目"},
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
		return 1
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
		return 1
	}
	valid := map[string]skills.Info{}
	for _, si := range sum.Skills {
		valid[si.Path] = si
	}

	e, err := newEngine()
	if err != nil {
		fmt.Fprintf(os.Stderr, "cachepal: %v\n", err)
		return 1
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
		return emit(out)
	}

	results := e.executor.Execute(ctx, cands, !*yes, clean.MethodTrash)
	out.Results = results
	for _, r := range results {
		for _, m := range r.Moved {
			out.Reclaimed += m.Size
		}
	}
	return emit(out)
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
