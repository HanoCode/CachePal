//go:build !windows

package quarantine

import (
	"errors"
	"syscall"
)

// isCrossDevice 判断 rename 失败是否因为跨卷。
func isCrossDevice(err error) bool { return errors.Is(err, syscall.EXDEV) }
