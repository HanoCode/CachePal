//go:build windows

package services

import (
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

type memoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys            uint64
	AvailPhys            uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

var kernel32 = windows.NewLazySystemDLL("kernel32.dll")
var globalMemoryStatusEx = kernel32.NewProc("GlobalMemoryStatusEx")

func windowsMemory() (memoryStatusEx, bool) {
	var mem memoryStatusEx
	mem.Length = uint32(unsafe.Sizeof(mem))
	r1, _, _ := globalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&mem)))
	return mem, r1 != 0
}

func platformHardware() HardwareInfoDTO {
	mem, ok := windowsMemory()
	if !ok {
		mem.TotalPhys = 0
	}
	return HardwareInfoDTO{
		DeviceName: "本机 Windows", CoreCount: runtime.NumCPU(), ThreadCount: runtime.NumCPU(),
		MemoryBytes: int64(mem.TotalPhys), OSName: "Windows", Arch: runtime.GOARCH,
	}
}

func platformDeviceStatus() DeviceStatusDTO {
	mem, ok := windowsMemory()
	if !ok || mem.TotalPhys == 0 {
		return DeviceStatusDTO{}
	}
	return DeviceStatusDTO{MemoryPercent: float64(mem.MemoryLoad), MemoryAvailable: true}
}
