package services

import (
	"context"
	"time"

	"github.com/HanoCode/CachePal/internal/core/space"
)

// lowDiskWatchEvery 是后台低空间检查间隔。与扫描解耦：即使从不主动打开
// 深度扫描，也能在空间跌破阈值时收到归因提醒。
const lowDiskWatchEvery = 5 * time.Minute

// lowDiskWatchLoop 每 5 分钟读一次卷容量（只 syscall.Statfs，不扫描文件），
// 低于阈值时发系统通知。通知正文附带最近一次扫描的增长榜首项作为归因，
// 让「空间不足」变成「空间不足 + 主要增长来自哪里」。
//
// 只在 LowDiskThresholdGb > 0 时生效（0 = 关闭，沿用既有语义）。
func (t *TaskService) lowDiskWatchLoop(ctx context.Context) {
	ticker := time.NewTicker(lowDiskWatchEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		st := t.settings()
		if st == nil || st.LowDiskThresholdGb <= 0 {
			continue
		}
		vol, ok := space.Read(homeDir())
		if !ok {
			continue
		}
		if vol.Free >= int64(st.LowDiskThresholdGb)<<30 {
			continue
		}
		title := trText(langOf(st), "notify.lowDiskTitle")
		body := trText(langOf(st), "notify.lowDiskBody", notifySize(vol.Free), st.LowDiskThresholdGb)
		if cause := lowDiskGrowthCause(); cause != "" {
			body = trText(langOf(st), "notify.lowDiskAttributed", notifySize(vol.Free), st.LowDiskThresholdGb, cause)
		}
		notify(title, body)
	}
}

// lowDiskGrowthCause 从已有扫描趋势快照里取 7 天增长最大的来源名，
// 不触发新扫描，纯读取本地持久化数据。无数据时返回空串。
func lowDiskGrowthCause() string {
	snaps := loadTrends()
	if len(snaps) < 2 {
		return ""
	}
	growth := growthBetween(snaps, snaps[len(snaps)-1], 7*24*time.Hour, time.Now())
	if len(growth) == 0 || growth[0].DeltaBytes <= 0 {
		return ""
	}
	label := growth[0].Label
	if label == "" {
		label = growth[0].ID
	}
	return label
}
