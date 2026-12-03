// Package scan 的「扫描范围」收窄。
//
// 用户在设置里限定扫描目录（ScanRoots）后，发现式规则原先把整棵搜索根
// （常见是 home）完整遍历一遍，再丢弃范围外的结果。在 home 这种十万级条目
// 的目录树上，这一趟遍历往往比真正的测量还慢，取消后也要等它走完。
//
// NarrowDiscoverRoots 在遍历前就把搜索根收窄到范围内：
//   - 搜索根位于范围之内（范围更宽或相同）→ 保留搜索根；
//   - 范围位于搜索根之内（范围更窄）→ 改为从范围根开始遍历；
//   - 两者无关 → 丢弃。
//
// 收窄只影响「从哪里开始找」，不改变匹配语义（标记文件、子目录、深度上限）。
package scan

import (
	"path/filepath"
	"strings"
)

// NarrowDiscoverRoots 按范围收窄发现式规则的搜索根。scope 为空（未限定范围）
// 时原样返回。
func NarrowDiscoverRoots(scope, roots []string, home string) []string {
	if len(scope) == 0 {
		return roots
	}
	norm := normalizeScope(scope, home)
	if len(norm) == 0 {
		return roots
	}
	seen := map[string]bool{}
	var out []string
	add := func(p string) {
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	for _, root := range roots {
		cleanRoot := filepath.Clean(expandHome(root, home))
		for _, sc := range norm {
			switch {
			case pathContains(sc, cleanRoot):
				// 搜索根位于范围之内：保留搜索根，范围过滤在测量时照常生效。
				add(cleanRoot)
			case pathContains(cleanRoot, sc):
				// 范围位于搜索根之内：从范围根开始找，不再遍历整棵搜索根。
				add(sc)
			}
			// 其余情况两者无关：丢弃，避免为了找项目而遍历整棵无关目录树。
		}
	}
	return out
}

// pathContains(dir, p) 报告 dir 是否等于 p 或为 p 的祖先。
// 按路径段比较，因此 "/a/bc" 不在 "/a/b" 之下。
func pathContains(dir, p string) bool {
	if dir == p {
		return true
	}
	prefix := dir
	if !strings.HasSuffix(prefix, string(filepath.Separator)) {
		prefix += string(filepath.Separator)
	}
	return strings.HasPrefix(p, prefix)
}
