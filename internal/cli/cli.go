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
	"time"

	"github.com/HanoCode/CachePal/internal/core/clean"
	"github.com/HanoCode/CachePal/internal/core/guard"
	"github.com/HanoCode/CachePal/internal/core/rule"
	"github.com/HanoCode/CachePal/internal/core/safety"
	"github.com/HanoCode/CachePal/internal/core/scan"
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
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "cachepal scan: 未知参数 %q\n", fs.Arg(0))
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
			{"name": "scan", "args": []string{"--scope <盘符或目录，逗号分隔>"}, "desc": "只读扫描，输出候选 JSON；范围缺省读取设置"},
			{"name": "clean", "args": []string{"--ids <a,b>", "--yes", "--scope <盘符或目录，逗号分隔>"}, "desc": "清理指定规则；缺省 dry-run；范围缺省读取设置"},
			{"name": "schema", "args": []string{}, "desc": "输出本 schema"},
		},
	})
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
