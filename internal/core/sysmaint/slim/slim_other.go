//go:build !windows

package slim

// 非 Windows 平台无系统瘦身（docs/sysmaint-design.md §3.6）。

// Items 返回空。
func Items() []Item { return nil }

// StartWinSxSAnalyze 恒 false。
func StartWinSxSAnalyze(onDone func(WinSxSResult)) bool { return false }
