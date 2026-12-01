//go:build windows

package dirindex

import (
	"context"
	"path/filepath"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

func newPlatformWatcher() Watcher { return rdcWatcher{} }

// rdcWatcher 用 ReadDirectoryChangesW（watchSubtree=true）为每个根开一个句柄。
// 缓冲区溢出时内核返回 0 字节，表示事件丢失，此时整体置脏。
// USN Journal 能回放历史，但需要卷句柄（通常要管理员），列为二期。
type rdcWatcher struct{}

func (rdcWatcher) Name() string         { return "readdirchanges" }
func (rdcWatcher) ReplaysHistory() bool { return false }

const rdcFilter = windows.FILE_NOTIFY_CHANGE_FILE_NAME | windows.FILE_NOTIFY_CHANGE_DIR_NAME |
	windows.FILE_NOTIFY_CHANGE_SIZE | windows.FILE_NOTIFY_CHANGE_LAST_WRITE |
	windows.FILE_NOTIFY_CHANGE_ATTRIBUTES

func (rdcWatcher) Start(ctx context.Context, roots []string, sink Sink) error {
	var wg sync.WaitGroup
	errCh := make(chan error, len(roots))
	for _, root := range roots {
		p, err := windows.UTF16PtrFromString(root)
		if err != nil {
			continue
		}
		h, err := windows.CreateFile(p, windows.FILE_LIST_DIRECTORY,
			windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
			windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
		if err != nil {
			sink.InvalidateAll()
			return err
		}
		wg.Add(1)
		go func(root string, h windows.Handle) {
			defer wg.Done()
			defer windows.CloseHandle(h)
			buf := make([]byte, 64*1024)
			for {
				var n uint32
				// 同步调用；ctx 取消时由外层 CancelIoEx 打断。
				err := windows.ReadDirectoryChanges(h, &buf[0], uint32(len(buf)), true, rdcFilter, &n, nil, 0)
				if err != nil {
					if ctx.Err() == nil {
						sink.InvalidateAll()
						errCh <- err
					}
					return
				}
				if n == 0 {
					sink.InvalidateAll() // 溢出
					continue
				}
				for off := uint32(0); ; {
					info := (*windows.FileNotifyInformation)(unsafe.Pointer(&buf[off]))
					name := windows.UTF16ToString(unsafe.Slice(&info.FileName, info.FileNameLength/2))
					sink.MarkChanged(filepath.Join(root, name))
					if info.NextEntryOffset == 0 {
						break
					}
					off += info.NextEntryOffset
				}
			}
		}(root, h)
		go func(h windows.Handle) {
			<-ctx.Done()
			_ = windows.CancelIoEx(h, nil)
		}(h)
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-ctx.Done():
		<-done
		return ctx.Err()
	case err := <-errCh:
		return err
	}
}
