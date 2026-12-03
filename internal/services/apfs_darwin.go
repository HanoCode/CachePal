//go:build darwin

package services

import (
	"context"
	"strings"
	"time"

	"github.com/HanoCode/CachePal/internal/core/executil"
)

// detectAPFS runs `tmutil listlocalsnapshots /` and counts local snapshots.
// Read-only. Failure returns Supported=true, Count=0 (best effort).
func detectAPFS() APFSDTO {
	out := APFSDTO{Supported: true, Snapshots: []string{}}
	// 固定系统目录解析 tmutil：只读查询，不读 PATH。
	raw, err := executil.Run(context.Background(), 10*time.Second, "tmutil", "listlocalsnapshots", "/")
	if err != nil {
		out.Hint = "无法读取 APFS 本地快照"
		return out
	}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "Snapshots") {
			continue
		}
		out.Snapshots = append(out.Snapshots, line)
	}
	out.Count = len(out.Snapshots)
	if out.Count > 0 {
		out.Hint = "存在 APFS 本地快照，实际可回收空间可能小于显示值"
	}
	return out
}
