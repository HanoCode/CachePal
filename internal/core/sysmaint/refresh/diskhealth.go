//go:build windows

package refresh

import (
	"context"
	"os/exec"
	"strings"
	"time"
)

// ReadDiskHealth 通过 PowerShell 只读查询物理磁盘健康状态。
// 查询失败返回 Unknown，不伪造读数。
func ReadDiskHealth(ctx context.Context) DiskHealth {
	cctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, "powershell", "-NoProfile", "-NonInteractive",
		"-Command", "Get-PhysicalDisk | Select-Object -First 1 -ExpandProperty HealthStatus").Output()
	if err != nil {
		return DiskHealth{Status: "Unknown", Detail: "无法读取磁盘健康状态：" + err.Error()}
	}
	status := strings.TrimSpace(string(out))
	if status == "" {
		return DiskHealth{Status: "Unknown", Detail: "系统未返回磁盘健康状态"}
	}
	h := DiskHealth{Status: status, Detail: "来自 Get-PhysicalDisk 的只读状态"}
	// 机械盘且未优化时给出建议；不代为执行。
	mediaCtx, cancelMedia := context.WithTimeout(ctx, 12*time.Second)
	defer cancelMedia()
	if media, err := exec.CommandContext(mediaCtx, "powershell", "-NoProfile", "-NonInteractive",
		"-Command", "Get-PhysicalDisk | Select-Object -First 1 -ExpandProperty MediaType").Output(); err == nil {
		if strings.EqualFold(strings.TrimSpace(string(media)), "HDD") {
			h.Optimized = "reindex"
		}
	}
	return h
}
