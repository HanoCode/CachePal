//go:build windows

package diskanalysis

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// SystemToolsWindows Windows 系统工具实现。
type SystemToolsWindows struct {
	PowerShellTimeout time.Duration // PowerShell 命令超时时间
}

// NewSystemToolsWindows 创建 Windows 系统工具实例。
func NewSystemToolsWindows() *SystemToolsWindows {
	return &SystemToolsWindows{
		PowerShellTimeout: 30 * time.Second,
	}
}

// DuSizeWindows 使用 PowerShell 获取目录大小。
func (st *SystemToolsWindows) DuSize(ctx context.Context, path string) (int64, error) {
	path = filepath.Clean(path)

	// 检查路径是否存在且是目录
	if info, err := os.Lstat(path); err != nil {
		return 0, fmt.Errorf("路径不存在: %s: %w", path, err)
	} else if !info.IsDir() {
		return 0, fmt.Errorf("不是目录: %s", path)
	}

	// PowerShell 命令：递归计算目录大小
	// 使用 Measure-Object 计算总和，避免浮点数精度问题
	psCmd := fmt.Sprintf(`Get-ChildItem -LiteralPath "%s" -Recurse -File -ErrorAction SilentlyContinue | Measure-Object -Property Length -Sum | Select-Object -ExpandProperty Sum`,
		strings.ReplaceAll(path, `"`, `\"`))

	ctx, cancel := context.WithTimeout(ctx, st.PowerShellTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, "powershell", "-Command", psCmd)
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return 0, fmt.Errorf("PowerShell 命令超时: %s", path)
		}
		if exitErr, ok := err.(*exec.ExitError); ok {
			return 0, fmt.Errorf("PowerShell 命令失败: %s: %v", path, string(exitErr.Stderr))
		}
		return 0, fmt.Errorf("执行 PowerShell 命令失败: %s: %w", path, err)
	}

	output := strings.TrimSpace(string(out))
	if output == "" {
		// 空目录或只有子目录
		return 0, nil
	}

	size, err := strconv.ParseInt(output, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("解析 PowerShell 输出失败: %q: %w", output, err)
	}

	return size, nil
}

// FindLargeFilesWindows 使用 PowerShell 查找大文件。
func (st *SystemToolsWindows) FindLargeFiles(ctx context.Context, root string, threshold int64) ([]LargeFileInfo, error) {
	root = filepath.Clean(root)

	if info, err := os.Lstat(root); err != nil {
		return nil, fmt.Errorf("根目录不存在: %s: %w", root, err)
	} else if !info.IsDir() {
		return nil, fmt.Errorf("不是目录: %s", root)
	}

	ctx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()

	// PowerShell 命令：查找大于阈值的大文件
	psCmd := fmt.Sprintf(`Get-ChildItem -LiteralPath "%s" -Recurse -File -ErrorAction SilentlyContinue | Where-Object { $_.Length -gt %d } | ForEach-Object { "{0}|{1}|{2}" -f $_.FullName, $_.Length, $_.LastWriteTime.Ticks }`,
		strings.ReplaceAll(root, `"`, `\"`), threshold)

	cmd := exec.CommandContext(ctx, "powershell", "-Command", psCmd)
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return nil, fmt.Errorf("查找大文件超时: %s", root)
		}
		if exitErr, ok := err.(*exec.ExitError); ok && exitErr.ExitCode() != 0 {
			// PowerShell 错误但可能找到了部分文件
			if len(out) > 0 {
				// 继续解析已有的输出
			} else {
				return nil, fmt.Errorf("查找大文件失败: %s: %v", root, string(exitErr.Stderr))
			}
		} else {
			return nil, fmt.Errorf("执行查找命令失败: %s: %w", root, err)
		}
	}

	var files []LargeFileInfo
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")

	for _, line := range lines {
		if line == "" {
			continue
		}

		parts := strings.SplitN(line, "|", 3)
		if len(parts) != 3 {
			continue
		}

		path := parts[0]
		size, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil {
			continue
		}

		ticks, err := strconv.ParseInt(parts[2], 10, 64)
		if err != nil {
			continue
		}

		// Windows ticks 是从 0001-01-01 开始的 100 纳秒间隔
		modTime := time.Unix(0, ticks*100)

		files = append(files, LargeFileInfo{
			Path:    path,
			Size:    size,
			ModTime: modTime,
		})
	}

	return files, nil
}

// QuickScanWithPowerShell 使用 PowerShell 进行快速扫描。
func (st *SystemToolsWindows) QuickScanWithPowerShell(ctx context.Context, dirs []string) (map[string]int64, error) {
	results := make(map[string]int64)

	for _, dir := range dirs {
		size, err := st.DuSize(ctx, dir)
		if err != nil {
			fmt.Printf("警告: 无法扫描目录 %s: %v\n", dir, err)
			continue
		}
		results[dir] = size
	}

	return results, nil
}
