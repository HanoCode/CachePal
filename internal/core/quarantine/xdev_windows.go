//go:build windows

package quarantine

import (
	"errors"
	"syscall"
)

// errorNotSameDevice 是 Windows 的 ERROR_NOT_SAME_DEVICE。
const errorNotSameDevice = syscall.Errno(17)

// isCrossDevice 判断 rename 失败是否因为跨卷。
func isCrossDevice(err error) bool { return errors.Is(err, errorNotSameDevice) }
