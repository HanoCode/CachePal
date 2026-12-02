package archive

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// GenericFile 是一个「长期未访问、值得保留」的普通文件候选。
type GenericFile struct {
	Path    string
	Size    int64
	ModTime time.Time
}

// GenericPolicy 是旧文件归档的保守判定条件。
// 只有同时满足「超过 MinAgeDays 未修改」且「大小在 [MinMB, MaxMB] 区间」
// 的普通文件才会入选；目录、符号链接、隐藏文件、已在归档目录内的文件一律跳过。
type GenericPolicy struct {
	MinAgeDays int
	MinMB      int64
	MaxMB      int64
}

// DefaultGenericPolicy 返回保守默认值：90 天未改、1MB–2048MB。
func DefaultGenericPolicy() GenericPolicy {
	return GenericPolicy{MinAgeDays: 90, MinMB: 1, MaxMB: 2048}
}

// SelectGeneric 递归发现 roots 下符合条件的旧文件，按大小降序返回，最多 limit 条。
// denyRoots 里的目录整棵跳过（归档冷目录、隔离区等，避免把归档再归档）。
// home 仅用于展开 ~；本函数只读，不修改任何文件。
func SelectGeneric(roots []string, denyRoots []string, p GenericPolicy, now time.Time, limit int) []GenericFile {
	if p.MinAgeDays <= 0 {
		p = DefaultGenericPolicy()
	}
	if limit <= 0 {
		limit = 50
	}
	home, _ := os.UserHomeDir()
	deny := make([]string, 0, len(denyRoots))
	for _, d := range denyRoots {
		if strings.HasPrefix(d, "~/") && home != "" {
			d = filepath.Join(home, d[2:])
		}
		deny = append(deny, filepath.Clean(d))
	}
	minBytes := p.MinMB << 20
	maxBytes := p.MaxMB << 20
	out := make([]GenericFile, 0, limit)
	seen := map[string]bool{}
	for _, root := range roots {
		if strings.HasPrefix(root, "~/") && home != "" {
			root = filepath.Join(home, root[2:])
		}
		root = filepath.Clean(root)
		if root == "" {
			continue
		}
		_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil || len(out) >= limit*4 {
				return nil // 跳过不可读目录；限制遍历规模
			}
			if d.IsDir() {
				for _, bad := range deny {
					if path == bad || strings.HasPrefix(path, bad+string(filepath.Separator)) {
						return filepath.SkipDir
					}
				}
				// 跳过隐藏目录与 node_modules 等开发产物目录。
				name := d.Name()
				if strings.HasPrefix(name, ".") || name == "node_modules" || name == "target" {
					if path != root {
						return filepath.SkipDir
					}
				}
				return nil
			}
			if d.Type()&os.ModeSymlink != 0 || seen[path] {
				return nil
			}
			name := d.Name()
			if strings.HasPrefix(name, ".") {
				return nil // 隐藏文件
			}
			fi, err := d.Info()
			if err != nil || fi.Size() < minBytes || (maxBytes > 0 && fi.Size() > maxBytes) {
				return nil
			}
			if now.Sub(fi.ModTime()) < time.Duration(p.MinAgeDays)*24*time.Hour {
				return nil
			}
			seen[path] = true
			out = append(out, GenericFile{Path: path, Size: fi.Size(), ModTime: fi.ModTime()})
			return nil
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Size > out[j].Size })
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// GenericArchivePath 返回通用文件的冷存储目标路径：按年月分目录，
// 保留原文件名 + .gz。冷根必须在 deny-list 中（见 rules/_shared.toml）。
func GenericArchivePath(root, srcPath string, modTime time.Time) string {
	return filepath.Join(root, modTime.Format("200601"), filepath.Base(srcPath)+".gz")
}
