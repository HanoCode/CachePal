package guard

import (
	"bytes"
	"context"
	"encoding/csv"
	"path/filepath"
	"strings"
)

// Lister 枚举系统中正在运行的进程名（不含路径）。
type Lister interface {
	Running(ctx context.Context) ([]string, error)
}

// SystemLister 通过操作系统命令枚举进程：unix 用 ps，windows 用 tasklist。
type SystemLister struct{}

// Running 实现 Lister。
func (SystemLister) Running(ctx context.Context) ([]string, error) {
	return listProcesses(ctx)
}

// parsePSOutput 解析 `ps -axo comm=` 的输出。comm 可能是完整路径，只取 basename。
func parsePSOutput(out []byte) []string {
	var names []string
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		names = append(names, filepath.Base(line))
	}
	return names
}

// parseTasklistCSV 解析 `tasklist /FO CSV /NH` 的输出，去掉 .exe 后缀。
// 无 CSV 结构的提示行（如 "INFO: No tasks..."）会作为单字段记录保留，匹配时不会误中。
func parseTasklistCSV(out []byte) ([]string, error) {
	r := csv.NewReader(bytes.NewReader(out))
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	recs, err := r.ReadAll()
	if err != nil {
		return nil, err
	}
	var names []string
	for _, rec := range recs {
		if len(rec) == 0 {
			continue
		}
		name := strings.TrimSpace(rec[0])
		if name == "" {
			continue
		}
		if strings.HasSuffix(strings.ToLower(name), ".exe") {
			name = name[:len(name)-len(".exe")]
		}
		names = append(names, name)
	}
	return names, nil
}
