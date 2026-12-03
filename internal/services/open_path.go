package services

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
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

func openSystemPath(path string, isFile bool) string {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", path)
	case "windows":
		if isFile {
			cmd = exec.Command("cmd", "/c", "start", "", path)
		} else {
			cmd = exec.Command("explorer", path)
		}
	default:
		cmd = exec.Command("xdg-open", path)
	}
	// 使用 Start 而非 Run：explorer 即使打开成功也常返回非零退出码，不应视为失败。
	if err := cmd.Start(); err != nil {
		return err.Error()
	}
	// 后台回收子进程，避免僵尸进程。
	go func() { _ = cmd.Wait() }()
	return ""
}
