// 大文件清理与重复文件清理的 CLI 入口：只读扫描，stdout 输出单份 JSON。
// 遵循本包总原则——CLI 不提供删除入口（删除只经 GUI 的确认清单走回收站）。
package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/HanoCode/CachePal/internal/core/duplicates"
	"github.com/HanoCode/CachePal/internal/core/largefiles"
)

// cmdLargeFiles 只读扫描大文件：`cachepal large-files [--roots a,b] [--min-mb 100]`。
func cmdLargeFiles(args []string) int {
	fs := flag.NewFlagSet("large-files", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	rootsFlag := fs.String("roots", "", "扫描根目录，逗号分隔；缺省读取设置 largeFilesRoots，再缺省为用户主目录")
	minMB := fs.Int("min-mb", 100, "最小文件大小（MB）；低于 50 时按 50MB 硬下限执行")
	limit := fs.Int("limit", 0, "最多返回条数（0 = 不额外截断，后端硬上限 2000）")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "cachepal large-files: 未知参数 %q\n", fs.Arg(0))
		return 2
	}

	def := loadFileCleanDefaults()
	if !flagWasSet(fs, "min-mb") && def.LargeMinMB > 0 {
		*minMB = def.LargeMinMB
	}
	roots := resolveFileCleanRoots(*rootsFlag, def.LargeRoots)

	e, err := newEngine()
	if err != nil {
		fmt.Fprintf(os.Stderr, "cachepal: %v\n", err)
		return 4
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	scanner := largefiles.New()
	res, err := scanner.Scan(ctx, roots, int64(*minMB)<<20, largefiles.Exclusions{}, e.policy.Check, nil)
	if err != nil {
		fmt.Fprintf(os.Stderr, "cachepal large-files: 扫描失败: %v\n", err)
		return 4
	}
	if *limit > 0 && *limit < len(res.Entries) {
		res.Entries = res.Entries[:*limit]
		res.ReturnedCount = len(res.Entries)
	}
	return emit(res)
}

// cmdDupes 只读检测重复文件：`cachepal dupes [--roots a,b] [--min-kb 200]`。
func cmdDupes(args []string) int {
	fs := flag.NewFlagSet("dupes", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	rootsFlag := fs.String("roots", "", "扫描根目录，逗号分隔；缺省读取设置 duplicateFilesRoots，再缺省为用户主目录")
	minKB := fs.Int("min-kb", 200, "最小文件大小（KB）")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "cachepal dupes: 未知参数 %q\n", fs.Arg(0))
		return 2
	}

	def := loadFileCleanDefaults()
	if !flagWasSet(fs, "min-kb") && def.DupMinKB > 0 {
		*minKB = def.DupMinKB
	}
	roots := resolveFileCleanRoots(*rootsFlag, def.DupRoots)

	e, err := newEngine()
	if err != nil {
		fmt.Fprintf(os.Stderr, "cachepal: %v\n", err)
		return 4
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	scanner := duplicates.New()
	rep, err := scanner.Scan(ctx, roots, int64(*minKB)<<10, duplicates.Exclusions{}, e.policy.Check, nil)
	if err != nil {
		fmt.Fprintf(os.Stderr, "cachepal dupes: 扫描失败: %v\n", err)
		return 4
	}
	return emit(rep)
}

// fileCleanDefaults 是设置文件中与本模块相关的字段。
type fileCleanDefaults struct {
	LargeRoots []string
	LargeMinMB int
	DupRoots   []string
	DupMinKB   int
}

// loadFileCleanDefaults 从 GUI 设置文件读取根与阈值缺省值。
// 与 loadSettingsScope 同款轻量解析（CLI 不依赖 services 包，它绑定 Wails）。
func loadFileCleanDefaults() fileCleanDefaults {
	var path string
	if cfgDir, err := os.UserConfigDir(); err == nil {
		path = filepath.Join(cfgDir, "CachePal", "settings.json")
	} else if home, herr := os.UserHomeDir(); herr != nil {
		return fileCleanDefaults{}
	} else {
		path = filepath.Join(home, ".cachepal", "settings.json")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return fileCleanDefaults{}
	}
	var st struct {
		LargeFilesRoots     []string `json:"largeFilesRoots"`
		LargeFileMinMB      int      `json:"largeFileMinMB"`
		DuplicateFilesRoots []string `json:"duplicateFilesRoots"`
		DuplicateFileMinKB  int      `json:"duplicateFileMinKB"`
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		return fileCleanDefaults{}
	}
	return fileCleanDefaults{
		LargeRoots: st.LargeFilesRoots,
		LargeMinMB: st.LargeFileMinMB,
		DupRoots:   st.DuplicateFilesRoots,
		DupMinKB:   st.DuplicateFileMinKB,
	}
}

// resolveFileCleanRoots 决定扫描根：显式指定优先；否则用设置缺省根；
// 都为空则回落用户主目录。
func resolveFileCleanRoots(flagVal string, defaultRoots []string) []string {
	if roots := splitCSV(flagVal); len(roots) > 0 {
		return roots
	}
	if len(defaultRoots) > 0 {
		return defaultRoots
	}
	home, _ := os.UserHomeDir()
	return []string{home}
}

// flagWasSet 报告标准库 flag 是否被显式传入（flag.FlagSet 没有 Changed）。
func flagWasSet(fs *flag.FlagSet, name string) bool {
	set := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == name {
			set = true
		}
	})
	return set
}
