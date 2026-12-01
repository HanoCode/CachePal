//go:build linux

package dirindex

import (
	"context"
	"io/fs"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/unix"
)

func newPlatformWatcher() Watcher { return inotifyWatcher{} }

// inotifyWatcher 用 inotify 递归监听。inotify 不递归，需为每个子目录加 watch；
// 超过 fs.inotify.max_user_watches 时 AddWatch 返回 ENOSPC，此时整体降级。
type inotifyWatcher struct{}

func (inotifyWatcher) Name() string         { return "inotify" }
func (inotifyWatcher) ReplaysHistory() bool { return false }

const inotifyMask = unix.IN_CREATE | unix.IN_DELETE | unix.IN_MODIFY | unix.IN_MOVED_FROM |
	unix.IN_MOVED_TO | unix.IN_DELETE_SELF | unix.IN_MOVE_SELF | unix.IN_ATTRIB

func (inotifyWatcher) Start(ctx context.Context, roots []string, sink Sink) error {
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		sink.InvalidateAll()
		return err
	}
	defer unix.Close(fd)

	wds := map[int32]string{}
	add := func(dir string) error {
		wd, err := unix.InotifyAddWatch(fd, dir, inotifyMask|unix.IN_ONLYDIR|unix.IN_DONT_FOLLOW)
		if err != nil {
			return err
		}
		wds[int32(wd)] = dir
		return nil
	}
	for _, root := range roots {
		walkErr := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || !d.IsDir() {
				return nil
			}
			return add(p)
		})
		if walkErr != nil {
			sink.InvalidateAll()
			return walkErr
		}
	}

	buf := make([]byte, 64*1024)
	pfd := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// 500ms 轮询 ctx，避免阻塞读无法退出。
		if _, err := unix.Poll(pfd, 500); err != nil && err != unix.EINTR {
			sink.InvalidateAll()
			return err
		}
		n, err := unix.Read(fd, buf)
		if err == unix.EAGAIN {
			continue
		}
		if err != nil {
			sink.InvalidateAll()
			return err
		}
		for off := 0; off+unix.SizeofInotifyEvent <= n; {
			ev := (*unix.InotifyEvent)(unsafe.Pointer(&buf[off]))
			nameBytes := buf[off+unix.SizeofInotifyEvent : off+unix.SizeofInotifyEvent+int(ev.Len)]
			off += unix.SizeofInotifyEvent + int(ev.Len)
			if ev.Mask&unix.IN_Q_OVERFLOW != 0 {
				sink.InvalidateAll()
				continue
			}
			dir := wds[ev.Wd]
			if dir == "" {
				continue
			}
			name := string(nameBytes)
			for i := 0; i < len(name); i++ {
				if name[i] == 0 {
					name = name[:i]
					break
				}
			}
			p := filepath.Join(dir, name)
			sink.MarkChanged(p)
			// 新建子目录需补 watch，否则其内部变化会漏报。
			if ev.Mask&unix.IN_ISDIR != 0 && ev.Mask&(unix.IN_CREATE|unix.IN_MOVED_TO) != 0 {
				if err := add(p); err != nil {
					sink.InvalidateAll()
				}
			}
		}
	}
}
