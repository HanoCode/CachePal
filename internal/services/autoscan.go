package services

import (
	"context"
	"strings"
	"time"

	"github.com/HanoCode/CachePal/internal/core/rule"
)

// autoScanCheckEvery 是定时清理的检查间隔；是否到期由 lastAutoScan 判定。
const autoScanCheckEvery = time.Hour

// autoScanInterval 把设置里的清理频率换算为扫描间隔。
func autoScanInterval(schedule string) time.Duration {
	switch schedule {
	case "daily":
		return 24 * time.Hour
	case "monthly":
		return 30 * 24 * time.Hour
	case "every3days":
		return 3 * 24 * time.Hour
	default:
		return 7 * 24 * time.Hour
	}
}

// autoScanLoop 按设置的频率在后台扫描，有可回收空间时通知用户。
// 它只扫描、不删除：删除必须由用户在确认清单中确认（DESIGN.md §3）。
func (t *TaskService) autoScanLoop(ctx context.Context) {
	ticker := time.NewTicker(autoScanCheckEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		st := t.settings()
		if st == nil || !st.AutoClean {
			continue
		}
		if !t.lastAutoScan.IsZero() && time.Since(t.lastAutoScan) < autoScanInterval(st.AutoCleanSchedule) {
			continue
		}
		t.lastAutoScan = time.Now()
		s, err := t.Scan()
		if err != nil {
			continue
		}
		if s.ReclaimableBytes > 0 && st.NotifyOnComplete {
			notify(trText(langOf(st), "notify.autoScanTitle"), trText(langOf(st), "notify.autoScanBody", notifySize(s.ReclaimableBytes)))
		}
	}
}

// applySystemFilter 在未开启「扫描系统级缓存」时移除系统级规则与系统级通用根。
// 用户目录下的通用根（如 ~/Library/Caches）即使标为 system 也保留，它们不需要管理员权限。
func (t *TaskService) applySystemFilter(reg *rule.Registry) *rule.Registry {
	st := t.settings()
	if st == nil || st.ScanSystemCaches {
		return reg
	}
	rules := reg.Rules[:0]
	for _, r := range reg.Rules {
		if r.EffectiveCategory() != "system" {
			rules = append(rules, r)
		}
	}
	reg.Rules = rules
	gens := reg.Generic[:0]
	for _, g := range reg.Generic {
		if g.Category == "system" && !strings.HasPrefix(g.Root, "~") {
			continue
		}
		gens = append(gens, g)
	}
	reg.Generic = gens
	return reg
}
