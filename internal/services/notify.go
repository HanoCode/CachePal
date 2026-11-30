package services

import (
	"context"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"
)

// sysNotifier 是系统通知服务。与 magpie 相同，首次需要时才启动：
// 启动时初始化，通知守护进程缺失会让应用无法启动。
type sysNotifier struct {
	once sync.Once
	ns   *notifications.NotificationService
	err  error
}

var notifier sysNotifier

func (n *sysNotifier) start() error {
	n.once.Do(func() {
		ns := notifications.New()
		// 在主线程启动：Windows 的 toast 激活器注册在当前线程上。
		if err := application.InvokeSyncWithError(func() error {
			return ns.ServiceStartup(context.Background(), application.ServiceOptions{})
		}); err != nil {
			n.err = err
			log.Println("notifications:", err)
			return
		}
		n.ns = ns
	})
	return n.err
}

// notify 发送一条系统通知；服务不可用时只记日志，不影响清理流程。
func notify(title, body string) {
	// 没有运行中的应用（如单元测试）时不发通知，避免在无主线程的环境里启动通知服务。
	if application.Get() == nil {
		return
	}
	if err := notifier.start(); err != nil {
		return
	}
	id := fmt.Sprintf("cachepal-%d", time.Now().UnixNano())
	if err := notifier.ns.SendNotification(notifications.NotificationOptions{ID: id, Title: title, Body: body}); err != nil {
		log.Println("notification:", err)
	}
}

// notifySize 把字节数格式化为人类可读文本。
func notifySize(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.2f %cB", float64(b)/float64(div), "KMGTPE"[exp])
}

// notifyCleanDone 清理结束后，按设置「清理完成后通知」决定是否发送；文案跟随设置语言。
func (t *TaskService) notifyCleanDone(r CleanResultDTO) {
	st := t.settings()
	if st == nil || !st.NotifyOnComplete {
		return
	}
	lang := langOf(st)
	title := trText(lang, "notify.cleanDone")
	body := trText(lang, "notify.freed", notifySize(r.Reclaimed))
	if r.FailedCount > 0 {
		title = trText(lang, "notify.cleanFailed")
		body += trText(lang, "notify.failedCount", r.FailedCount)
	}
	notify(title, body)
}

// notifyLowDisk 可用空间低于设置的阈值时提醒；阈值为 0 表示关闭。
func (t *TaskService) notifyLowDisk(s SummaryDTO) {
	st := t.settings()
	if st == nil || st.LowDiskThresholdGb <= 0 || s.Disk.TotalBytes == 0 {
		return
	}
	if s.Disk.FreeBytes >= int64(st.LowDiskThresholdGb)<<30 {
		return
	}
	lang := langOf(st)
	notify(trText(lang, "notify.lowDiskTitle"), trText(lang, "notify.lowDiskBody", notifySize(s.Disk.FreeBytes), st.LowDiskThresholdGb))
}
