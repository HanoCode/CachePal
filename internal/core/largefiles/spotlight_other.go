//go:build !darwin

package largefiles

import (
	"context"
	"fmt"
)

// ScanSpotlight 在非 macOS 平台没有对应的系统索引命令，直接拒绝快速扫描；
// 完整扫描仍可用，避免把遍历伪装成 Spotlight 结果。
func (s *Scanner) ScanSpotlight(_ context.Context, _ []string, _ int64, _ Exclusions, _ ProtectedCheck, _ func(Progress)) (Result, error) {
	return Result{}, fmt.Errorf("快速扫描仅支持 macOS，请使用完整扫描")
}
