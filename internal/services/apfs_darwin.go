//go:build darwin

package services

import (
	"os/exec"
	"strings"
)

// detectAPFS runs `tmutil listlocalsnapshots /` and counts local snapshots.
// Read-only. Failure returns Supported=true, Count=0 (best effort).
func detectAPFS() APFSDTO {
	out := APFSDTO{Supported: true, Snapshots: []string{}}
	cmd := exec.Command("tmutil", "listlocalsnapshots", "/")
	raw, err := cmd.Output()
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
