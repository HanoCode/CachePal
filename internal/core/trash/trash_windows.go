//go:build windows

package trash

import (
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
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
		size := fileSize(p)
		if err := recycleOne(p); err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("recycle %q: %w", p, err)
			}
			continue
		}
		trashed := ""
		if recycled, _, findErr := findRecycleItem(p); findErr == nil {
			trashed = recycled
		}
		moved = append(moved, Entry{
			OriginalPath: p,
			TrashedName:  trashed,
			Size:         size,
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

// Restore 通过回收站索引找到 $R 文件并移回原路径。SHFileOperation 的回收站
// 删除不返回目标路径，因此不能像 macOS 那样直接 rename。
func (WindowsTrash) Restore(ctx context.Context, entry Entry) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	original := filepath.Clean(entry.OriginalPath)
	if _, err := os.Lstat(original); err == nil {
		return fmt.Errorf("original path already exists; refusing to overwrite")
	}

	recycled := entry.TrashedName
	meta := ""
	if recycled != "" {
		dir, base := filepath.Dir(recycled), filepath.Base(recycled)
		if strings.HasPrefix(base, "$R") {
			meta = filepath.Join(dir, "$I"+strings.TrimPrefix(base, "$R"))
		}
	}
	if recycled == "" {
		r, i, err := findRecycleItem(original)
		if err != nil {
			return err
		}
		recycled, meta = r, i
	}
	if _, err := os.Lstat(recycled); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(original), 0o755); err != nil {
		return err
	}
	if err := shellMove(recycled, original); err != nil {
		return err
	}
	if meta != "" {
		_ = os.Remove(meta)
	}
	return nil
}

func findRecycleItem(original string) (recycled, meta string, err error) {
	sid, err := currentUserSID()
	if err != nil {
		return "", "", err
	}
	drives, err := windows.GetLogicalDrives()
	if err != nil {
		return "", "", err
	}
	want := normalizeRecyclePath(original)
	for i := 0; i < 26; i++ {
		if drives&(1<<uint(i)) == 0 {
			continue
		}
		root := filepath.Join(string(rune('A'+i))+":\\", "$Recycle.Bin", sid)
		entries, readErr := os.ReadDir(root)
		if readErr != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasPrefix(e.Name(), "$I") {
				continue
			}
			metaPath := filepath.Join(root, e.Name())
			path, parseErr := readRecycleMeta(metaPath)
			if parseErr != nil || normalizeRecyclePath(path) != want {
				continue
			}
			recycledPath := filepath.Join(root, "$R"+strings.TrimPrefix(e.Name(), "$I"))
			if _, statErr := os.Lstat(recycledPath); statErr != nil {
				continue
			}
			return recycledPath, metaPath, nil
		}
	}
	return "", "", os.ErrNotExist
}

func currentUserSID() (string, error) {
	token := windows.GetCurrentProcessToken()
	defer token.Close()
	user, err := token.GetTokenUser()
	if err != nil {
		return "", err
	}
	if user == nil || user.User.Sid == nil {
		return "", fmt.Errorf("cannot resolve current user SID")
	}
	return user.User.Sid.String(), nil
}

func normalizeRecyclePath(path string) string {
	path = strings.TrimPrefix(path, `\\?\`)
	path = filepath.Clean(path)
	return strings.ToLower(path)
}

func readRecycleMeta(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	if len(raw) < 28 {
		return "", fmt.Errorf("recycle metadata too short")
	}
	version := binary.LittleEndian.Uint64(raw[0:8])
	pathLen := int(binary.LittleEndian.Uint32(raw[24:28]))
	start := 28
	if pathLen <= 0 || start+pathLen*2 > len(raw) {
		if version != 1 {
			return "", fmt.Errorf("invalid recycle metadata path length")
		}
		start = 24
		pathLen = (len(raw) - start) / 2
	}
	if pathLen <= 0 || start+pathLen*2 > len(raw) {
		return "", fmt.Errorf("invalid recycle metadata path")
	}
	u := make([]uint16, 0, pathLen)
	for i := 0; i < pathLen; i++ {
		u = append(u, binary.LittleEndian.Uint16(raw[start+i*2:start+i*2+2]))
	}
	for len(u) > 0 && u[len(u)-1] == 0 {
		u = u[:len(u)-1]
	}
	return string(utf16.Decode(u)), nil
}

func shellMove(from, to string) error {
	fromPtr, err := syscall.UTF16PtrFromString(from + "\x00")
	if err != nil {
		return err
	}
	toPtr, err := syscall.UTF16PtrFromString(to + "\x00")
	if err != nil {
		return err
	}
	op := &shFileOpW{
		Func:  1, // FO_MOVE
		Flags: FOF_NOCONFIRMATION | FOF_SILENT | FOF_NOERRORUI,
		PFrom: (*uint16)(unsafe.Pointer(fromPtr)),
		PTo:   (*uint16)(unsafe.Pointer(toPtr)),
	}
	ret, _, _ := procSHFileOperationW.Call(uintptr(unsafe.Pointer(op)))
	if ret != 0 {
		return fmt.Errorf("SHFileOperation move failed: 0x%x", ret)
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
