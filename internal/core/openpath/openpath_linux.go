//go:build !darwin && !windows

package openpath

import (
	"github.com/HanoCode/CachePal/internal/core/executil"
)

// Open 通过系统目录中的 xdg-open / gio 打开路径。
// 不经过 shell：路径作为单独 argv 传入；找不到工具时返回错误而不是静默。
func Open(path string, kind Kind) error {
	clean, err := Validate(path, kind)
	if err != nil {
		return err
	}
	target := clean
	if kind == Reveal {
		// Linux 没有统一的「定位并选中」协议，退化为打开其父目录。
		target = filepathDir(clean)
	}
	if bin, err := executil.Lookup("xdg-open"); err == nil {
		return startDetached(bin, target)
	}
	if bin, err := executil.Lookup("gio"); err == nil {
		return startDetached(bin, "open", target)
	}
	return errNoOpener
}
