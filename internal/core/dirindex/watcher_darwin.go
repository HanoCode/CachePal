//go:build darwin && cgo

package dirindex

/*
#cgo LDFLAGS: -framework CoreServices
#include <CoreServices/CoreServices.h>
#include <dispatch/dispatch.h>
#include <stdlib.h>

extern void goFSEventsCallback(uintptr_t handle, size_t n, char **paths, FSEventStreamEventFlags *flags);

static void cachepalFSEventsCB(ConstFSEventStreamRef ref, void *info, size_t n, void *paths,
                               const FSEventStreamEventFlags flags[], const FSEventStreamEventId ids[]) {
	goFSEventsCallback((uintptr_t)info, n, (char **)paths, (FSEventStreamEventFlags *)flags);
}

static FSEventStreamRef cachepalFSEventsCreate(uintptr_t handle, CFArrayRef paths, FSEventStreamEventId since) {
	FSEventStreamContext ctx = {0, (void *)handle, NULL, NULL, NULL};
	return FSEventStreamCreate(NULL, cachepalFSEventsCB, &ctx, paths, since, 1.0,
		kFSEventStreamCreateFlagFileEvents | kFSEventStreamCreateFlagNoDefer | kFSEventStreamCreateFlagWatchRoot);
}

static int cachepalFSEventsStart(FSEventStreamRef s, dispatch_queue_t q) {
	FSEventStreamSetDispatchQueue(s, q);
	return FSEventStreamStart(s) ? 1 : 0;
}

static void cachepalFSEventsStop(FSEventStreamRef s) {
	FSEventStreamStop(s);
	FSEventStreamInvalidate(s);
	FSEventStreamRelease(s);
}

static void cachepalDrainRelease(dispatch_queue_t q) {
	dispatch_sync(q, ^{});
	dispatch_release(q);
}

static dispatch_queue_t cachepalQueue(void) {
	return dispatch_queue_create("com.hanocode.cachepal.fsevents", DISPATCH_QUEUE_SERIAL);
}
*/
import "C"

import (
	"context"
	"runtime/cgo"
	"unsafe"
)

func newPlatformWatcher() Watcher { return fseventsWatcher{} }

// fseventsWatcher 用 FSEvents 递归监听。FSEvents 本身支持按 event ID 回放
// 历史（sinceWhen），但需要持久化 lastEventId + 卷 UUID 防止卷被替换后误用；
// 骨架阶段从 SinceNow 开始，ReplaysHistory=false，冷启动仍全量。
// 二期：持久化 FSEventsGetCurrentEventId() 与 FSEventsCopyUUIDForDevice，
// 校验一致后以 sinceWhen 启动并置 ReplaysHistory=true。
type fseventsWatcher struct{}

func (fseventsWatcher) Name() string         { return "fsevents" }
func (fseventsWatcher) ReplaysHistory() bool { return false }

// 需要整体置脏的标志：内核/用户态丢事件、根目录变化、卷挂载变化。
const fseventsLossFlags = C.kFSEventStreamEventFlagMustScanSubDirs |
	C.kFSEventStreamEventFlagUserDropped | C.kFSEventStreamEventFlagKernelDropped |
	C.kFSEventStreamEventFlagEventIdsWrapped | C.kFSEventStreamEventFlagRootChanged |
	C.kFSEventStreamEventFlagMount | C.kFSEventStreamEventFlagUnmount

//export goFSEventsCallback
func goFSEventsCallback(handle C.uintptr_t, n C.size_t, paths **C.char, flags *C.FSEventStreamEventFlags) {
	sink := cgo.Handle(handle).Value().(Sink)
	ps := unsafe.Slice(paths, int(n))
	fs := unsafe.Slice(flags, int(n))
	for i := range ps {
		if fs[i]&fseventsLossFlags != 0 {
			sink.InvalidateAll()
			continue
		}
		sink.MarkChanged(C.GoString(ps[i]))
	}
}

func (fseventsWatcher) Start(ctx context.Context, roots []string, sink Sink) error {
	if len(roots) == 0 {
		<-ctx.Done()
		return ctx.Err()
	}
	h := cgo.NewHandle(sink)
	defer h.Delete()

	cfPaths := make([]C.CFStringRef, 0, len(roots))
	for _, r := range roots {
		cs := C.CString(r)
		cfPaths = append(cfPaths, C.CFStringCreateWithCString(C.kCFAllocatorDefault, cs, C.kCFStringEncodingUTF8))
		C.free(unsafe.Pointer(cs))
	}
	arr := C.CFArrayCreate(C.kCFAllocatorDefault, (*unsafe.Pointer)(unsafe.Pointer(&cfPaths[0])),
		C.CFIndex(len(cfPaths)), &C.kCFTypeArrayCallBacks)
	for _, s := range cfPaths {
		C.CFRelease(C.CFTypeRef(s))
	}
	defer C.CFRelease(C.CFTypeRef(arr))

	stream := C.cachepalFSEventsCreate(C.uintptr_t(h), arr, C.kFSEventStreamEventIdSinceNow)
	if stream == nil {
		sink.InvalidateAll()
		return ErrUnavailable
	}
	q := C.cachepalQueue()
	if C.cachepalFSEventsStart(stream, q) == 0 {
		C.FSEventStreamInvalidate(stream)
		C.FSEventStreamRelease(stream)
		sink.InvalidateAll()
		return ErrUnavailable
	}
	<-ctx.Done()
	C.cachepalFSEventsStop(stream)
	// 串行队列上排一个空任务并等待，确保回调全部结束后才释放 handle。
	C.cachepalDrainRelease(q)
	return ctx.Err()
}
