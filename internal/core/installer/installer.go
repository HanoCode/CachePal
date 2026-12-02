// Package installer 发现下载目录等位置中可安全清理的安装包。
// 只读扫描：本包不删除文件；删除由 services 层经 clean 管线进回收站。
package installer

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

// Item 是一个发现的安装包。
type Item struct {
	Name     string `json:"name"`
	Path     string `json:"path"`
	Size     int64  `json:"size"`
	Modified string `json:"modified"`
	Source   string `json:"source"` // 所在位置标签
	Kind     string `json:"kind"`   // 扩展名（不含点）
}

// Result 是一次扫描结果。
type Result struct {
	Roots      []string `json:"roots"`
	Items      []Item   `json:"items"`
	TotalBytes int64    `json:"totalBytes"`
	ScannedAt  string   `json:"scannedAt"`
	Errors     []string `json:"errors,omitempty"`
}

// windowsMinAge 是 Windows .msi 的最小留存天数（对齐参考实现：只处理至少 14 天未变动的安装包）。
const windowsMinAge = 14 * 24 * time.Hour

// macOS 允许的安装包扩展名；zip 仅在文件名含 installer/setup 时纳入，避免误删普通压缩包。
var macExtensions = map[string]bool{
	".dmg": true, ".pkg": true, ".mpkg": true, ".iso": true, ".xip": true,
}

// Scan 扫描 roots 下的安装包。protected 返回 error 时跳过该路径。
// 只遍历一层（ downloads / 桌面等位置不递归子目录），避免误入用户资料。
func Scan(ctx context.Context, roots []string, protected func(string) error) (Result, error) {
	res := Result{Roots: roots, Items: []Item{}, ScannedAt: time.Now().UTC().Format(time.RFC3339)}
	seen := map[string]bool{}
	now := time.Now()
	for _, root := range roots {
		if root == "" {
			continue
		}
		if err := ctx.Err(); err != nil {
			return res, err
		}
		abs, err := filepath.Abs(root)
		if err != nil {
			res.Errors = append(res.Errors, root+": "+err.Error())
			continue
		}
		info, err := os.Stat(abs)
		if err != nil || !info.IsDir() {
			continue
		}
		entries, err := os.ReadDir(abs)
		if err != nil {
			res.Errors = append(res.Errors, abs+": "+err.Error())
			continue
		}
		for _, e := range entries {
			if err := ctx.Err(); err != nil {
				return res, err
			}
			if e.IsDir() {
				continue
			}
			info, err := e.Info()
			if err != nil || !info.Mode().IsRegular() {
				continue
			}
			path := filepath.Join(abs, e.Name())
			if seen[path] {
				continue
			}
			if !installerFile(path, e.Name(), info.ModTime(), now) {
				continue
			}
			if protected != nil {
				if err := protected(path); err != nil {
					continue
				}
			}
			seen[path] = true
			ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(e.Name())), ".")
			res.Items = append(res.Items, Item{
				Name: e.Name(), Path: path, Size: info.Size(),
				Modified: info.ModTime().UTC().Format(time.RFC3339), Source: filepath.Base(abs), Kind: ext,
			})
			res.TotalBytes += info.Size()
		}
	}
	sort.Slice(res.Items, func(i, j int) bool { return res.Items[i].Size > res.Items[j].Size })
	return res, nil
}

// installerFile 判断一个文件是否为可清理的安装包。
// Windows 只收 .msi 且 ≥14 天；其他平台按扩展名与 zip 名称判断。
func installerFile(path, name string, mod, now time.Time) bool {
	ext := strings.ToLower(filepath.Ext(name))
	if runtimeGOOS() == "windows" {
		if ext != ".msi" || now.Sub(mod) < windowsMinAge {
			return false
		}
		return isOLECompound(path)
	}
	if macExtensions[ext] {
		return true
	}
	if ext == ".zip" {
		lower := strings.ToLower(name)
		return strings.Contains(lower, "installer") || strings.Contains(lower, "setup")
	}
	return false
}

// isOLECompound 检查 MSI 文件头是否为 OLE 复合文档（D0 CF 11 E0 A1 B1 1A E1）。
// 只排除明显损坏的文件；不做完整 MSI 数据库解析。
func isOLECompound(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, 8)
	if _, err := f.Read(buf); err != nil {
		return false
	}
	return string(buf) == "\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1"
}

// DefaultRoots 返回当前平台的默认扫描位置（只返回真实存在的目录）。
func DefaultRoots(home string) []string {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if home == "" {
		return nil
	}
	if runtimeGOOS() == "windows" {
		return existing([]string{filepath.Join(home, "Downloads"), filepath.Join(home, "Desktop")})
	}
	return existing([]string{
		filepath.Join(home, "Downloads"),
		filepath.Join(home, "Desktop"),
		filepath.Join(home, "Library", "Caches", "Homebrew"),
		filepath.Join(home, "Library", "Containers", "com.apple.mail", "Data", "Library", "Mail Downloads"),
		filepath.Join(home, "Library", "Mobile Documents", "com~apple~CloudDocs", "Downloads"),
	})
}

func existing(paths []string) []string {
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		if info, err := os.Stat(p); err == nil && info.IsDir() {
			out = append(out, p)
		}
	}
	return out
}

// runtimeGOOS 便于跨平台单测替换。
var runtimeGOOS = func() string { return runtime.GOOS }
