//go:build !windows

package refresh

import "context"

// ReadDiskHealth 在非 Windows 平台由 sysstatus.MachineInfo.SSD 提供 SMART 信息；
// 这里返回 Unknown，避免重复实现不同厂商的接口。
func ReadDiskHealth(context.Context) DiskHealth {
	return DiskHealth{Status: "Unknown", Detail: "请使用设备状态页中的 SSD 健康信息"}
}
