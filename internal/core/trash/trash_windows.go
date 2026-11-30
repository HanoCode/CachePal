//go:build windows

package trash

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"
)

// WindowsTrash sends items to the Recycle Bin via SHFileOperationW.
type WindowsTrash struct{}

// New returns the platform trash backend.
func New() Trash { return WindowsTrash{} }

// Name identifies this backend in reports.
func (WindowsTrash) Name() string { return "Windows Recycle Bin" }

// Available reports whether the shell is available to perform the move.
func (WindowsTrash) Available() bool {
	// SHFileOperationW is always present on Windows 10/11; report true.
	return true
}

// Move sends each path to the Recycle Bin, one call per path so a single
// failure does not abort the batch.
func (WindowsTrash) Move(ctx context.Context, paths []string) ([]Entry, error) {
	var moved []Entry
	var firstErr error
	for _, p := range paths {
		if ctx.Err() != nil {
			return moved, ctx.Err()
		}
		if err := recycleOne(p); err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("recycle %q: %w", p, err)
			}
			continue
		}
		moved = append(moved, Entry{
			OriginalPath: p,
			TrashedName:  "", // OS-managed; undo uses the recycle API in M2
			Size:         fileSize(p),
			MovedAt:      time.Now().UTC().Format(time.RFC3339),
		})
	}
	return moved, firstErr
}

// recycleOne moves a single path to the Recycle Bin.
func recycleOne(path string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	// SHFileOperationW wants a double-NUL-terminated list.
	from, err := syscall.UTF16PtrFromString(abs + "\x00")
	if err != nil {
		return err
	}
	op := &shFileOpW{
		Func:  FO_DELETE,
		Flags: FOF_ALLOWUNDO | FOF_NOCONFIRMATION | FOF_SILENT | FOF_NOERRORUI,
		PFrom: (*uint16)(unsafe.Pointer(from)),
	}
	ret, _, _ := procSHFileOperationW.Call(uintptr(unsafe.Pointer(op)))
	if ret != 0 {
		return fmt.Errorf("SHFileOperationW failed: 0x%x", ret)
	}
	return nil
}

func fileSize(path string) int64 {
	fi, err := os.Stat(path)
	if err != nil || fi.IsDir() {
		return 0
	}
	return fi.Size()
}

const (
	FO_DELETE = 3
	// FOF_ALLOWUNDO sends the file to the Recycle Bin instead of deleting.
	FOF_ALLOWUNDO      = 0x40
	FOF_NOCONFIRMATION = 0x10
	FOF_SILENT         = 0x4
	FOF_NOERRORUI      = 0x400
)

type shFileOpW struct {
	Hwnd   uintptr
	Func   uint32
	Flags  uint32
	PFrom  *uint16
	PTo    *uint16
	FLAny  uint16
	FAnyOp uint32
	PName  *uint16
}

var (
	modshell32           = syscall.NewLazyDLL("shell32.dll")
	procSHFileOperationW = modshell32.NewProc("SHFileOperationW")
)
