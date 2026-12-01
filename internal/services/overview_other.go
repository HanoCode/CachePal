//go:build !darwin && !linux && !windows

package services

import "runtime"

func platformHardware() HardwareInfoDTO {
	return HardwareInfoDTO{DeviceName: "本机", CoreCount: runtime.NumCPU(), ThreadCount: runtime.NumCPU(), OSName: runtime.GOOS, Arch: runtime.GOARCH}
}

func platformDeviceStatus() DeviceStatusDTO { return DeviceStatusDTO{} }
