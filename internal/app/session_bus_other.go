//go:build !linux

package app

// sessionBusAvailable 非 Linux 平台无需 D-Bus，恒为可用。
func sessionBusAvailable() bool { return true }
