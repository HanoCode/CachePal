//go:build !darwin

package diskanalysis

import "context"

// spotlightQuickSource 在非 macOS 平台没有可用的系统索引命令，直接报告不可用，
// 由调用方回退到完整遍历。绝不把完整遍历伪装成快速结果。
func spotlightQuickSource(context.Context) QuickSource {
	return func(string, []QuickChild) ([]QuickSizes, error) {
		return nil, ErrQuickPathUnavailable
	}
}
