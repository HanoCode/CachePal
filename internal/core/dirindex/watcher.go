package dirindex

import (
	"context"
	"errors"
)

// ErrUnavailable 表示当前平台/构建没有可用的文件系统事件后端。
// 调用方据此降级为「每次全量」，不向用户报错。
var ErrUnavailable = errors.New("dirindex: 文件系统监听不可用")

// Sink 接收监听结果。实现必须并发安全（Index 满足）。
type Sink interface {
	MarkChanged(path string)
	// InvalidateAll 在事件丢失（队列溢出、监听中断）时调用。
	InvalidateAll()
}

// Watcher 是三平台事件后端的统一抽象。
type Watcher interface {
	// Start 订阅 roots（递归），阻塞直到 ctx 取消或后端失败。
	// 失败返回前必须调用 sink.InvalidateAll()：中断期间的变化无从得知。
	Start(ctx context.Context, roots []string, sink Sink) error
	// Name 用于诊断日志（"fsevents" / "inotify" / "readdirchanges" / "none"）。
	Name() string
	// ReplaysHistory 表示后端能回放进程未运行期间的变化（仅 FSEvents）。
	// 为 false 时，进程启动后第一次扫描前必须 InvalidateAll。
	ReplaysHistory() bool
}

// noopWatcher 是降级后端：不监听，Start 立即返回 ErrUnavailable。
type noopWatcher struct{}

func (noopWatcher) Start(_ context.Context, _ []string, sink Sink) error {
	sink.InvalidateAll()
	return ErrUnavailable
}
func (noopWatcher) Name() string         { return "none" }
func (noopWatcher) ReplaysHistory() bool { return false }

// Run 是推荐的接入方式：按平台选后端，启动前按 ReplaysHistory 处理冷启动，
// 后端失败时降级（索引全部置脏，后续扫描即全量），不返回错误给上层。
// 返回实际使用的后端名，便于写入扫描诊断。
func Run(ctx context.Context, idx *Index, roots []string, logf func(string, ...any)) string {
	w := newPlatformWatcher()
	if !w.ReplaysHistory() {
		idx.InvalidateAll()
	}
	go func() {
		if err := w.Start(ctx, roots, idx); err != nil && !errors.Is(err, context.Canceled) && logf != nil {
			logf("dirindex: %s 监听结束，降级为全量扫描: %v", w.Name(), err)
		}
	}()
	return w.Name()
}
