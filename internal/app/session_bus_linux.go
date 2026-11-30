//go:build linux

package app

import "github.com/godbus/dbus/v5"

// sessionBusAvailable 报告 D-Bus session bus 是否可用（与 magpie bus_linux.go 一致）。
func sessionBusAvailable() bool {
	_, err := dbus.SessionBus()
	return err == nil
}
