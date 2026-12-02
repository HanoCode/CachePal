package scan

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// defaultDiscoverDepth 是规则未声明 discover_depth 时的最大搜索深度。
const defaultDiscoverDepth = 6

// discoverMaxVisit 限制单次发现最多遍历的条目数，避免在超大目录树上长时间阻塞扫描。
const discoverMaxVisit = 200000

// discoverSkipNames 是发现时不进入的目录名：依赖、版本库，以及各平台的用户数据目录。
var discoverSkipNames = map[string]bool{
	"node_modules":              true,
	".git":                      true,
	"Library":                   true, // macOS 用户库
	"AppData":                   true, // Windows 用户数据
	"$RECYCLE.BIN":              true,
	"System Volume Information": true,
}

// DiscoverProjectDirs 是 discoverProjectDirs 的导出包装。projects 包按项目维度
// 汇总缓存时必须用同一套「标记文件 → 项目目录 → 子目录」语义，否则界面里
// 「深度清理」和「项目清理」会数出两套不同的项目。
func DiscoverProjectDirs(ctx context.Context, roots []string, marker, subdir string, maxDepth int) []string {
	if maxDepth <= 0 {
		maxDepth = defaultDiscoverDepth
	}
	return discoverProjectDirs(ctx, roots, marker, subdir, maxDepth)
}

// discoverProjectDirs 在 roots 下查找包含 marker 文件的项目目录，并返回其 subdir 子目录的绝对路径。
// 只返回真实存在的目录；不跟随符号链接；遍历受深度与条目数上限约束，并响应 ctx 取消。
// 项目目录本身位于 root 之下，深度 0 为 root。
func discoverProjectDirs(ctx context.Context, roots []string, marker, subdir string, maxDepth int) []string {
	seen := map[string]bool{}
	var out []string
	visited := 0
	for _, root := range roots {
		info, err := os.Lstat(root)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if ctx.Err() != nil || visited > discoverMaxVisit {
				return filepath.SkipAll
			}
			if err != nil {
				return nil // 无权限等不可读条目直接跳过
			}
			visited++
			if d.IsDir() {
				if p == root {
					return nil
				}
				name := d.Name()
				// 隐藏目录、依赖与版本库目录、平台用户数据目录，以及输出目录本身都不进入。
				if strings.HasPrefix(name, ".") || discoverSkipNames[name] || name == subdir {
					return filepath.SkipDir
				}
				if depthOf(root, p) > maxDepth {
					return filepath.SkipDir
				}
				return nil
			}
			if d.Name() != marker || !d.Type().IsRegular() {
				return nil
			}
			target := filepath.Join(filepath.Dir(p), subdir)
			ti, err := os.Lstat(target)
			if err != nil || !ti.IsDir() || ti.Mode()&os.ModeSymlink != 0 {
				return nil
			}
			if !seen[target] {
				seen[target] = true
				out = append(out, target)
			}
			return nil
		})
	}
	sort.Strings(out)
	return out
}

// depthOf 返回路径 p 相对 root 的目录层数；root 本身为 0。
func depthOf(root, p string) int {
	rel, err := filepath.Rel(root, p)
	if err != nil || rel == "." {
		return 0
	}
	return strings.Count(rel, string(filepath.Separator)) + 1
}
