//go:build darwin

package diskanalysis

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// SystemTools 提供系统工具集成的扫描功能。
type SystemTools struct {
	// 配置选项
	DuTimeout   time.Duration // du 命令超时时间
	FindTimeout time.Duration // find 命令超时时间
}

// NewSystemTools 创建新的系统工具实例。
func NewSystemTools() *SystemTools {
	return &SystemTools{
		DuTimeout:   30 * time.Second,
		FindTimeout: 120 * time.Second,
	}
}

// DuSize 使用 /usr/bin/du 获取目录磁盘使用量。
// 比 Go 实现的遍历快几倍，特别是对于大目录树。
func (st *SystemTools) DuSize(ctx context.Context, path string) (int64, error) {
	path = filepath.Clean(path)

	// 检查路径是否存在且是目录
	if info, err := os.Lstat(path); err != nil {
		return 0, fmt.Errorf("路径不存在: %s: %w", path, err)
	} else if !info.IsDir() {
		return 0, fmt.Errorf("不是目录: %s", path)
	}

	// 设置超时上下文
	ctx, cancel := context.WithTimeout(ctx, st.DuTimeout)
	defer cancel()

	// 执行 du 命令：-skx 表示以 KB 为单位（-k），仅统计当前文件系统（-x），汇总（-s）
	cmd := exec.CommandContext(ctx, "/usr/bin/du", "-skx", path)
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return 0, fmt.Errorf("du 命令超时: %s", path)
		}
		// 部分目录可能无权限，返回错误但允许继续
		if exitErr, ok := err.(*exec.ExitError); ok && exitErr.ExitCode() != 0 {
			return 0, fmt.Errorf("du 命令失败: %s: %v", path, string(exitErr.Stderr))
		}
		return 0, fmt.Errorf("执行 du 命令失败: %s: %w", path, err)
	}

	// 解析输出：第一列是以 KB 为单位的磁盘使用量
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) == 0 {
		return 0, fmt.Errorf("du 输出为空: %s", path)
	}

	// 取最后一行（du 可能输出多行）
	lastLine := lines[len(lines)-1]
	fields := strings.Fields(lastLine)
	if len(fields) < 2 {
		return 0, fmt.Errorf("du 输出格式错误: %q", lastLine)
	}

	kb, err := strconv.ParseInt(fields[0], 10, 64)
	if err != nil {
		return 0, fmt.Errorf("解析 du 输出失败: %q: %w", fields[0], err)
	}

	return kb * 1024, nil // 转换为字节
}

// FindLargeFiles 使用 /usr/bin/find 查找大文件。
func (st *SystemTools) FindLargeFiles(ctx context.Context, root string, threshold int64) ([]LargeFileInfo, error) {
	root = filepath.Clean(root)

	// 检查根目录
	if info, err := os.Lstat(root); err != nil {
		return nil, fmt.Errorf("根目录不存在: %s: %w", root, err)
	} else if !info.IsDir() {
		return nil, fmt.Errorf("不是目录: %s", root)
	}

	// 设置超时上下文
	ctx, cancel := context.WithTimeout(ctx, st.FindTimeout)
	defer cancel()

	// 计算 KB 阈值（find 的 -size 参数使用）
	kb := (threshold + 1023) / 1024 // 向上取整到 KB

	// 执行 find 命令：-x 不跨越文件系统，-type f 只找普通文件
	// -size +Nk 表示大于 N KB，-print0 以 null 分隔输出
	cmd := exec.CommandContext(ctx, "/usr/bin/find", "-x", root,
		"-type", "f",
		"-size", fmt.Sprintf("+%dk", kb),
		"-print0")

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("创建管道失败: %w", err)
	}

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("启动 find 命令失败: %w", err)
	}

	var files []LargeFileInfo
	scanner := bufio.NewScanner(stdout)
	scanner.Split(scanNullTerminated)

	for scanner.Scan() {
		path := scanner.Text()
		if path == "" {
			continue
		}

		// 获取文件信息
		info, err := os.Stat(path)
		if err != nil {
			// 文件可能已被删除，跳过
			continue
		}

		// 二次检查大小（find 的 KB 阈值可能不够精确）
		if info.Size() < threshold {
			continue
		}

		files = append(files, LargeFileInfo{
			Path:    path,
			Size:    info.Size(),
			ModTime: info.ModTime(),
		})
	}

	// 等待命令完成
	if err := cmd.Wait(); err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return files, fmt.Errorf("find 命令超时，已获取 %d 个文件", len(files))
		}
		// 部分错误是可接受的（如权限不足）
		if exitErr, ok := err.(*exec.ExitError); ok && exitErr.ExitCode() != 0 {
			// find 返回 1 表示有错误但可能找到了部分文件
			if exitErr.ExitCode() == 1 && len(files) > 0 {
				return files, nil
			}
		}
		return nil, fmt.Errorf("find 命令失败: %w", err)
	}

	return files, nil
}

// scanNullTerminated 扫描器分割函数，用于处理 null 分隔的输入。
func scanNullTerminated(data []byte, atEOF bool) (advance int, token []byte, err error) {
	if atEOF && len(data) == 0 {
		return 0, nil, nil
	}

	if i := bytes.IndexByte(data, 0); i >= 0 {
		return i + 1, data[0:i], nil
	}

	if atEOF {
		return len(data), data, nil
	}

	return 0, nil, nil
}

// LargeFileInfo 大文件信息。
type LargeFileInfo struct {
	Path    string    `json:"path"`
	Size    int64     `json:"size"`
	ModTime time.Time `json:"modTime"`
}

// QuickScanWithDu 使用 du 进行快速扫描。
func (st *SystemTools) QuickScanWithDu(ctx context.Context, dirs []string) (map[string]int64, error) {
	results := make(map[string]int64)

	for _, dir := range dirs {
		size, err := st.DuSize(ctx, dir)
		if err != nil {
			// 记录错误但继续处理其他目录
			fmt.Printf("警告: 无法扫描目录 %s: %v\n", dir, err)
			continue
		}
		results[dir] = size
	}

	return results, nil
}

// HybridScanner 混合扫描器，结合系统工具和 Go 实现。
type HybridScanner struct {
	SystemTools    *SystemTools
	Scanner        *Scanner
	UseSystemTools bool // 是否使用系统工具
}

// NewHybridScanner 创建混合扫描器。
func NewHybridScanner(root string) *HybridScanner {
	return &HybridScanner{
		SystemTools:    NewSystemTools(),
		Scanner:        &Scanner{Root: root},
		UseSystemTools: true,
	}
}

// ScanHybrid 执行混合扫描。
func (hs *HybridScanner) ScanHybrid(ctx context.Context) (*Result, error) {
	if !hs.UseSystemTools {
		return hs.Scanner.Scan(ctx)
	}

	// 尝试使用 du 进行快速扫描
	quickResults, err := hs.SystemTools.QuickScanWithDu(ctx, []string{hs.Scanner.Root})
	if err == nil && len(quickResults) > 0 {
		// 成功使用系统工具，构建简化结果
		return hs.buildQuickResult(quickResults[hs.Scanner.Root]), nil
	}

	// 回退到标准扫描
	fmt.Printf("系统工具扫描失败，回退到标准扫描: %v\n", err)
	return hs.Scanner.Scan(ctx)
}

func (hs *HybridScanner) buildQuickResult(totalBytes int64) *Result {
	return &Result{
		SchemaVersion:   SchemaVersion,
		Root:            hs.Scanner.Root,
		ScannedAt:       time.Now(),
		TotalBytes:      totalBytes,
		TotalEntryCount: 0, // 快速扫描不统计条目数
		SkippedCount:    0,
		Coverage: Coverage{
			QuickPath: true, // 标记为快速路径结果
		},
		Entries:       nil,
		Hierarchy:     nil,
		Dirs:          nil,
		DirsTruncated: false,
	}
}
