//go:build !darwin && !windows

package sysstatus

// 非 macOS/Windows 平台的降级读数：只提供 Linux 的 /proc 事实，
// GPU、温度、风扇、功耗与电池保持未知，不用示例值伪造。

import (
	"bufio"
	"context"
	"os"
	"strconv"
	"strings"
	"syscall"
)

func cpuBusyTotal() (uint64, uint64) {
	data, err := os.ReadFile("/proc/stat")
	if err != nil {
		return 0, 0
	}
	fields := strings.Fields(strings.SplitN(string(data), "\n", 2)[0])
	if len(fields) < 5 || fields[0] != "cpu" {
		return 0, 0
	}
	var values [4]uint64
	for i := range values {
		values[i], err = strconv.ParseUint(fields[i+1], 10, 64)
		if err != nil {
			return 0, 0
		}
	}
	busy := values[0] + values[1] + values[3] // user + nice + system
	return busy, busy + values[2]
}

func readMemoryStatus() MemoryStatus {
	file, err := os.Open("/proc/meminfo")
	if err != nil {
		return MemoryStatus{}
	}
	defer file.Close()
	values := map[string]uint64{}
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) >= 2 {
			values[strings.TrimSuffix(fields[0], ":")], _ = strconv.ParseUint(fields[1], 10, 64)
		}
	}
	total, available := values["MemTotal"]*1024, values["MemAvailable"]*1024
	if total == 0 {
		return MemoryStatus{}
	}
	if available > total {
		available = total
	}
	return MemoryStatus{Total: total, Used: total - available, App: total - available, Cached: available, Pressure: 1}
}

func readDiskStat() DiskStat {
	var st syscall.Statfs_t
	if err := syscall.Statfs("/", &st); err != nil {
		return DiskStat{}
	}
	total := int64(st.Bsize) * int64(st.Blocks)
	free := int64(st.Bsize) * int64(st.Bavail)
	return DiskStat{Total: total, Used: total - free, Free: free}
}

func readLoadAvg() (l1, l5, l15 float64) {
	data, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return 0, 0, 0
	}
	fields := strings.Fields(string(data))
	if len(fields) < 3 {
		return 0, 0, 0
	}
	l1, _ = strconv.ParseFloat(fields[0], 64)
	l5, _ = strconv.ParseFloat(fields[1], 64)
	l15, _ = strconv.ParseFloat(fields[2], 64)
	return l1, l5, l15
}

func readBattery(context.Context) *BatteryStatus { return nil }
func readMachineInfo() MachineInfo               { return MachineInfo{Displays: []DisplayInfo{}} }
func newMachineSampler() machineSampler          { return nil }
