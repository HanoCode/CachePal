package services

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/HanoCode/CachePal/internal/core/openpath"
)

// expandHomePath 把开头的 "~" 展开为用户主目录；其余路径原样返回。
func expandHomePath(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, "~"+string(filepath.Separator)) {
		if h := homeDir(); h != "" {
			return filepath.Join(h, p[1:])
		}
	}
	return p
}

// OpenPath 用系统文件管理器打开目录（macOS: open，Windows: explorer，其他: xdg-open）。
// 目录不存在时先创建，使“打开”按钮对首次使用的规则目录也可用。
// 返回空串表示成功，否则返回错误信息（与 SaveSettings 的约定一致）。
func (s *SettingsService) OpenPath(p string) string {
	dir := expandHomePath(strings.TrimSpace(p))
	if dir == "" {
		return trText(langOfSettings(s), "err.emptyPath")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err.Error()
	}
	return openSystemPath(dir, false)
}

// OpenFile 打开指定文件；文件或其父目录不存在时安全创建，供自定义规则文件首次打开使用。
func (s *SettingsService) OpenFile(p string) string {
	path := expandHomePath(strings.TrimSpace(p))
	if path == "" {
		return trText(langOfSettings(s), "err.emptyPath")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err.Error()
	}
	if _, err := os.Stat(path); os.IsNotExist(err) {
		if err := os.WriteFile(path, []byte("version = 1\n"), 0o644); err != nil {
			return err.Error()
		}
	} else if err != nil {
		return err.Error()
	}
	return openSystemPath(path, true)
}

// openSystemPath 用系统文件管理器打开目录或文件。
//
// 统一走 openpath：绝对路径校验 + 平台原生 API，绝不经过 shell。
// 历史上 Windows 用 `cmd /c start "" <path>`，会把路径交给 cmd 解释，
// 渲染层一旦被注入即可借它打开网址或执行程序；现已移除该通道。
func openSystemPath(path string, isFile bool) string {
	kind := openpath.OpenDir
	if isFile {
		kind = openpath.OpenFile
	}
	if err := openpath.Open(path, kind); err != nil {
		return err.Error()
	}
	return ""
}
