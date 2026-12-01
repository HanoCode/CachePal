//go:build darwin

package sysstatus

// 原生绑定：sysctl（系统调用）与 mach host statistics（purego）。只读取并转换，
// 规则与采样逻辑放在 types.go / sampler.go；没有管理员权限要求。

import (
	"math/bits"
	"sync"
	"syscall"
	"unsafe"

	"github.com/ebitengine/purego"
)

// ---- libSystem: mach and libproc -----------------------------------------

var (
	machHostSelf     func() uint32
	hostStat64       func(host uint32, flavor int32, info unsafe.Pointer, count *uint32) int32
	hostStat         func(host uint32, flavor int32, info unsafe.Pointer, count *uint32) int32
	procPidRusage    func(pid int32, flavor int32, buf unsafe.Pointer) int32
	procListAllPids  func(buf unsafe.Pointer, size int32) int32
	procPidPathFn    func(pid int32, buf unsafe.Pointer, size uint32) int32
	procNameFn       func(pid int32, buf unsafe.Pointer, size uint32) int32
	procPidInfoFn    func(pid, flavor int32, arg uint64, buf unsafe.Pointer, size int32) int32
	procPidFdInfoFn  func(pid, fd, flavor int32, buf unsafe.Pointer, size int32) int32
	responsibleForFn func(pid int32) int32
	sysctlByNameFn   func(name *byte, oldp unsafe.Pointer, oldlenp *uintptr, newp unsafe.Pointer, newlen uintptr) int32
	hostPort         uint32

	nativeOnce sync.Once
	// Keep the 1/1 fallback if mach_timebase_info is unavailable or fails.
	nativeTimebase = machTimebaseInfo{numer: 1, denom: 1}
)

type machTimebaseInfo struct{ numer, denom uint32 }

// machTicksToNs uses a full-width product, saturating if even the result
// cannot fit in the uint64 nanosecond counter.
func machTicksToNs(ticks uint64, numer, denom uint32) uint64 {
	if numer == 0 || denom == 0 {
		return ticks
	}
	hi, lo := bits.Mul64(ticks, uint64(numer))
	if hi >= uint64(denom) {
		return ^uint64(0)
	}
	ns, _ := bits.Div64(hi, lo, uint64(denom))
	return ns
}

const (
	hostVMInfo64Flavor    = 4 // HOST_VM_INFO64
	hostCPULoadInfoFlavor = 3 // HOST_CPU_LOAD_INFO
)

// vmStats64 mirrors struct vm_statistics64 from XNU's mach/vm_statistics.h
// (rev2 layout, 8-byte aligned). The smoke test checks used memory against
// hw.memsize, which is what catches a wrong layout.
type vmStats64 struct {
	Free, Active, Inactive, Wire     uint32
	ZeroFill, Reactivations          uint64
	Pageins, Pageouts                uint64
	Faults, CowFaults, Lookups, Hits uint64
	Purges                           uint64
	Purgeable, Speculative           uint32
	Decompressions, Compressions     uint64
	Swapins, Swapouts                uint64
	CompressorPages, Throttled       uint32 // pages the compressor holds in physical memory
	ExternalPages, InternalPages     uint32
	TotalUncompressed                uint64 // uncompressed size of what sits in the compressor
	Swapped                          uint64
}

// hostCPULoad mirrors struct host_cpu_load_info: ticks per CPU state.
type hostCPULoad struct {
	Ticks [4]uint32 // user, system, idle, nice
}

// Offsets into rusage_info_v2, which starts with a 16-byte UUID and only
// ever appends fields, so these are stable across macOS versions.
const (
	riUserNs    = 16 // ri_user_time, Mach absolute time units; convert before use
	riSystemNs  = 24 // ri_system_time, Mach absolute time units
	riFootprint = 72 // ri_phys_footprint, the Activity Monitor "Memory" column
	riStartAbs  = 80 // ri_proc_start_abstime, identifies reused pids
)

func nativeInit() {
	nativeOnce.Do(func() {
		lib, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			return // the accessors below stay nil and report errors
		}
		if symbol, err := purego.Dlsym(lib, "mach_timebase_info"); err == nil {
			var readTimebase func(*machTimebaseInfo) int32
			purego.RegisterFunc(&readTimebase, symbol)
			var info machTimebaseInfo
			if readTimebase(&info) == 0 && info.numer != 0 && info.denom != 0 {
				nativeTimebase = info
			}
		}
		purego.RegisterLibFunc(&machHostSelf, lib, "mach_host_self")
		purego.RegisterLibFunc(&hostStat64, lib, "host_statistics64")
		purego.RegisterLibFunc(&hostStat, lib, "host_statistics")
		purego.RegisterLibFunc(&procPidRusage, lib, "proc_pid_rusage")
		purego.RegisterLibFunc(&procListAllPids, lib, "proc_listallpids")
		purego.RegisterLibFunc(&procPidPathFn, lib, "proc_pidpath")
		purego.RegisterLibFunc(&procNameFn, lib, "proc_name")
		purego.RegisterLibFunc(&procPidInfoFn, lib, "proc_pidinfo")
		purego.RegisterLibFunc(&procPidFdInfoFn, lib, "proc_pidfdinfo")
		purego.RegisterLibFunc(&sysctlByNameFn, lib, "sysctlbyname")
		// Private API: probe instead of hard-wiring it. When absent the
		// attribution falls back to executable names (see monitor.go).
		if _, err := purego.Dlsym(lib, "responsibility_get_pid_responsible_for_pid"); err == nil {
			purego.RegisterLibFunc(&responsibleForFn, lib, "responsibility_get_pid_responsible_for_pid")
		}
		if machHostSelf != nil {
			hostPort = machHostSelf()
		}
	})
}

// nativeVMStats reads the page statistics Activity Monitor derives from.
func nativeVMStats() (vmStats64, bool) {
	nativeInit()
	var vm vmStats64
	if hostStat64 == nil {
		return vm, false
	}
	count := uint32(unsafe.Sizeof(vm) / 4) // HOST_VM_INFO64_COUNT, in integers
	if hostStat64(hostPort, hostVMInfo64Flavor, unsafe.Pointer(&vm), &count) != 0 {
		return vmStats64{}, false
	}
	return vm, true
}

// nativeCPUTicks returns cumulative CPU ticks: user, system, idle, nice.
func nativeCPUTicks() (hostCPULoad, bool) {
	nativeInit()
	var c hostCPULoad
	if hostStat == nil {
		return c, false
	}
	count := uint32(unsafe.Sizeof(c) / 4)
	if hostStat(hostPort, hostCPULoadInfoFlavor, unsafe.Pointer(&c), &count) != 0 {
		return hostCPULoad{}, false
	}
	return c, true
}

// ---- sysctl wrappers ------------------------------------------------------

func nativeSysctlString(name string) string {
	v, err := syscall.Sysctl(name)
	if err != nil {
		return ""
	}
	return v
}

// nativeSysctlUint64 reads an integer sysctl through the real
// sysctlbyname, because darwin's syscall.Sysctl returns the raw value
// bytes as a string, not decimal text.
func nativeSysctlUint64(name string) uint64 {
	nativeInit()
	if sysctlByNameFn == nil {
		return 0
	}
	nameBuf := append([]byte(name), 0)
	var v uint64
	l := unsafe.Sizeof(v)
	if sysctlByNameFn(&nameBuf[0], unsafe.Pointer(&v), &l, nil, 0) != 0 {
		return 0
	}
	return v
}

// nativeSysctlRaw reads a struct sysctl's raw bytes through the real
// sysctlbyname. kern.boottime (struct timeval) and vm.loadavg (struct
// loadavg) come back as their C structs, not the text the sysctl CLI
// renders, so the raw bytes are what monitor.go's parsers want.
// (真机 verification P1-1 / P1-4.)
func nativeSysctlRaw(name string) []byte {
	nativeInit()
	if sysctlByNameFn == nil {
		return nil
	}
	nameBuf := append([]byte(name), 0)
	var l uintptr
	if sysctlByNameFn(&nameBuf[0], nil, &l, nil, 0) != 0 || l == 0 || l > 4096 {
		return nil
	}
	buf := make([]byte, l)
	if sysctlByNameFn(&nameBuf[0], unsafe.Pointer(&buf[0]), &l, nil, 0) != 0 {
		return nil
	}
	return buf
}

// nativeMachineInfo reads the About This Mac line: chip, memory, cores,
// macOS version and boot time. Unreadable fields come back zero or empty.
func nativeMachineInfo() (chip string, memory, cores uint64, osVersion string, bootTime int64) {
	return nativeSysctlString("machdep.cpu.brand_string"),
		nativeSysctlUint64("hw.memsize"),
		nativeSysctlUint64("hw.logicalcpu"),
		nativeSysctlString("kern.osproductversion"),
		parseBootTimeBytes(nativeSysctlRaw("kern.boottime"))
}
