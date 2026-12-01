//go:build !linux && !windows && !(darwin && cgo)

package dirindex

// 无 cgo 的 macOS 构建（如纯 Go 交叉编译的 CLI）及其他平台：不监听，
// 每次扫描全量。
func newPlatformWatcher() Watcher { return noopWatcher{} }
