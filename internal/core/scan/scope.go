package scan

import (
	"path/filepath"
	"runtime"
	"strings"
)

// normalizeScope 把用户设置的扫描范围规范化为绝对路径：展开 "~"、清理路径、去重。
// 空值与相对路径会被丢弃（相对路径依赖当前工作目录，含义不确定）。
// 仅有盘符的写法（如 "D:"）会补全为根目录（"D:\"）。
func normalizeScope(roots []string, home string) []string {
	var out []string
	seen := map[string]bool{}
	for _, r := range roots {
		r = strings.TrimSpace(r)
		if r == "" {
			continue
		}
		if len(r) == 2 && r[1] == ':' {
			r += string(filepath.Separator)
		}
		p := filepath.Clean(expandHome(r, home))
		if !filepath.IsAbs(p) {
			continue
		}
		key := p
		if runtime.GOOS == "windows" {
			key = strings.ToLower(p)
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, p)
	}
	return out
}

// WithScope 返回限定扫描范围的副本。roots 为空表示全盘（不限制）。
// 范围有两层作用：发现式规则（如项目 target/）改为只在范围内的目录里搜索；
// 固定路径规则与通用缓存根只保留位于范围内的候选，范围外的缓存既不计量也不出现。
func (s *Scanner) WithScope(roots []string) *Scanner {
	cp := *s
	cp.scope = normalizeScope(roots, s.home)
	return &cp
}

// inScope 报告路径 p 是否位于扫描范围内（等于范围根或在其之下）；未设置范围时恒为 true。
func (s *Scanner) inScope(p string) bool {
	if len(s.scope) == 0 {
		return true
	}
	p = filepath.Clean(p)
	for _, root := range s.scope {
		if p == root || underScopeDir(p, root) {
			return true
		}
	}
	return false
}

// filterScope 把固定路径规则的路径收窄到扫描范围内；未设置范围时原样返回。
// 路径位于范围内则保留；路径比范围更宽（范围位于其之下）则只取交集，即范围根本身；
// 与范围无关的路径丢弃。这样 ~/.npm/_cacache 配合范围 ~/.npm/_cacache/sub 时只统计 sub。
func (s *Scanner) filterScope(paths []string) []string {
	if len(s.scope) == 0 {
		return paths
	}
	out := make([]string, 0, len(paths))
	seen := map[string]bool{}
	add := func(p string) {
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	for _, p := range paths {
		p = filepath.Clean(p)
		if s.inScope(p) {
			add(p)
			continue
		}
		for _, root := range s.scope {
			if underScopeDir(root, p) {
				add(root)
			}
		}
	}
	return out
}

// underScopeDir 报告 p 是否严格位于目录 root 之下，按路径段比较，
// 因此 "/a/bc" 不在 "/a/b" 之下。Windows 下路径不区分大小写。
func underScopeDir(p, root string) bool {
	if runtime.GOOS == "windows" {
		p, root = strings.ToLower(p), strings.ToLower(root)
	}
	prefix := root
	if !strings.HasSuffix(prefix, string(filepath.Separator)) {
		prefix += string(filepath.Separator)
	}
	return strings.HasPrefix(p, prefix)
}
