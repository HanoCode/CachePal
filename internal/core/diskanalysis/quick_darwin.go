//go:build darwin

package diskanalysis

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// spotlightQuickSource 用 mdfind 查询单个目录下已索引文件的体积，
// 再按「直接子项」汇总。一次 mdfind 调用就能拿到整个目录（含深层）的
// 文件清单，因此在目录很多的全盘场景下，它比逐目录下钻完整扫描快得多。
//
// 代价是只覆盖已索引文件：未重建 Spotlight 索引的位置会明显偏小。
// 调用方必须把这一点如实展示给用户，不能当成完整结果。
func spotlightQuickSource(ctx context.Context) QuickSource {
	return func(dir string, children []QuickChild) ([]QuickSizes, error) {
		if len(children) == 0 {
			return nil, nil
		}
		if _, err := exec.LookPath("mdfind"); err != nil {
			return nil, ErrQuickPathUnavailable
		}

		// childByPath 用于把 mdfind 的绝对路径映射回直接子项。
		childByPath := make(map[string]int, len(children))
		for i, c := range children {
			childByPath[filepath.Clean(c.Path)] = i
		}
		prefix := dir
		if !strings.HasSuffix(prefix, string(filepath.Separator)) {
			prefix += string(filepath.Separator)
		}

		cmd := exec.CommandContext(ctx, "mdfind", "-onlyin", dir, "kMDItemFSSize >= 1")
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			return nil, ErrQuickPathUnavailable
		}
		if err := cmd.Start(); err != nil {
			return nil, ErrQuickPathUnavailable
		}
		sizes := make([]QuickSizes, len(children))
		lines := bufio.NewScanner(stdout)
		// 单行最长 1 MiB：极长路径仍可能超限，超限即视为本次快速路径不可信。
		lines.Buffer(make([]byte, 64*1024), 1<<20)
		for lines.Scan() {
			p := filepath.Clean(strings.TrimSpace(lines.Text()))
			if p == "" {
				continue
			}
			rest := strings.TrimPrefix(p, prefix)
			if rest == p {
				// mdfind 偶尔会返回根目录自身，不计入任何子项。
				continue
			}
			// 只归属到直接子项：取路径的第一段。
			first := rest
			if i := strings.IndexByte(rest, filepath.Separator); i >= 0 {
				first = rest[:i]
			}
			idx, ok := childByPath[filepath.Join(dir, first)]
			if !ok {
				continue
			}
			fi, statErr := os.Lstat(p)
			if statErr != nil || !fi.Mode().IsRegular() {
				continue
			}
			sizes[idx].Bytes += fi.Size()
			sizes[idx].Count++
			sizes[idx].Indexed = true
		}
		scanErr := lines.Err()
		waitErr := cmd.Wait()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if scanErr != nil || waitErr != nil {
			return nil, fmt.Errorf("%w: %v", ErrQuickPathUnavailable, errorsJoin(scanErr, waitErr))
		}
		return sizes, nil
	}
}

// errorsJoin 合并两个可空错误，保持可读的原因串。
func errorsJoin(a, b error) error {
	switch {
	case a != nil && b != nil:
		return fmt.Errorf("%v; %v", a, b)
	case a != nil:
		return a
	default:
		return b
	}
}
