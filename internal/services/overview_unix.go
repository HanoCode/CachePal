//go:build darwin || linux

package services

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

var overviewCommandCache = struct {
	sync.Mutex
	entries map[string]struct {
		output string
		at     time.Time
	}
}{entries: map[string]struct {
	output string
	at     time.Time
}{}}

func commandOutput(name string, args ...string) string {
	key := name + "\x00" + strings.Join(args, "\x00")
	overviewCommandCache.Lock()
	defer overviewCommandCache.Unlock()
	if cached, ok := overviewCommandCache.entries[key]; ok && time.Since(cached.at) < 10*time.Second {
		return cached.output
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).Output()
	output := strings.TrimSpace(string(out))
	if err != nil {
		output = ""
	}
	overviewCommandCache.entries[key] = struct {
		output string
		at     time.Time
	}{output, time.Now()}
	return output
}

func platformHardware() HardwareInfoDTO {
	h := HardwareInfoDTO{
		DeviceName:  "本机 " + runtime.GOOS,
		CoreCount:   runtime.NumCPU(),
		ThreadCount: runtime.NumCPU(),
		Arch:        runtime.GOARCH,
		OSName:      runtime.GOOS,
		CPUName:     unixCPUName(),
		GPUName:     "",
	}
	h.MemoryBytes = unixMemoryBytes()
	return h
}

func platformDeviceStatus() DeviceStatusDTO {
	used, ok := unixMemoryPercent()
	cpu, cpuOK := unixCPUPercent()
	return DeviceStatusDTO{
		CPUPercent:           cpu,
		MemoryPercent:        used,
		CPUAvailable:         cpuOK,
		MemoryAvailable:      ok,
		GPUAvailable:         false,
		TemperatureAvailable: false,
		NetworkAvailable:     false,
		DiskIOAvailable:      false,
	}
}

func unixCPUPercent() (float64, bool) {
	if runtime.GOOS == "darwin" {
		out := commandOutput("top", "-l", "1", "-n", "0")
		for _, line := range strings.Split(out, "\n") {
			if !strings.Contains(line, "CPU usage:") {
				continue
			}
			fields := strings.Fields(strings.TrimPrefix(line, "CPU usage:"))
			for i, field := range fields {
				if strings.HasSuffix(field, "%") && i+1 < len(fields) {
					if strings.Contains(fields[i+1], "user") || strings.Contains(fields[i+1], "sys") {
						continue
					}
				}
			}
			var idle float64
			for i, field := range fields {
				if strings.HasPrefix(field, "idle") && i > 0 {
					idle, _ = strconv.ParseFloat(strings.TrimSuffix(fields[i-1], "%"), 64)
				}
			}
			if idle > 0 || strings.Contains(line, "0.0% idle") {
				return 100 - idle, true
			}
		}
		return 0, false
	}
	data, err := os.ReadFile("/proc/stat")
	if err != nil {
		return 0, false
	}
	fields := strings.Fields(strings.SplitN(string(data), "\n", 2)[0])
	if len(fields) < 5 || fields[0] != "cpu" {
		return 0, false
	}
	var values [4]uint64
	for i := range values {
		values[i], err = strconv.ParseUint(fields[i+1], 10, 64)
		if err != nil {
			return 0, false
		}
	}
	total := values[0] + values[1] + values[2] + values[3]
	if total == 0 {
		return 0, false
	}
	return float64(total-values[3]) / float64(total) * 100, true
}

func unixCPUName() string {
	if runtime.GOOS == "darwin" {
		if v := commandOutput("sysctl", "-n", "machdep.cpu.brand_string"); v != "" {
			return v
		}
	}
	file, err := os.Open("/proc/cpuinfo")
	if err == nil {
		defer file.Close()
		scanner := bufio.NewScanner(file)
		for scanner.Scan() {
			parts := strings.SplitN(scanner.Text(), ":", 2)
			if len(parts) == 2 && strings.TrimSpace(parts[0]) == "model name" {
				return strings.TrimSpace(parts[1])
			}
		}
	}
	return ""
}

func unixMemoryBytes() int64 {
	values, ok := linuxMemoryValues()
	if ok {
		return int64(values["MemTotal"] * 1024)
	}
	if runtime.GOOS == "darwin" {
		v, _ := strconv.ParseInt(commandOutput("sysctl", "-n", "hw.memsize"), 10, 64)
		return v
	}
	return 0
}

func unixMemoryPercent() (float64, bool) {
	if runtime.GOOS == "darwin" {
		return darwinMemoryPercent()
	}
	values, ok := linuxMemoryValues()
	if !ok {
		return 0, false
	}
	total, available := values["MemTotal"], values["MemAvailable"]
	if total <= 0 || available < 0 || available > total {
		return 0, false
	}
	return (total - available) / total * 100, true
}

func darwinMemoryPercent() (float64, bool) {
	total, err := strconv.ParseFloat(commandOutput("sysctl", "-n", "hw.memsize"), 64)
	if err != nil || total <= 0 {
		return 0, false
	}
	pageSize, err := strconv.ParseFloat("", 64)
	if err != nil || pageSize <= 0 {
		pageSize = 4096
	}
	vm := commandOutput("vm_stat")
	values := map[string]float64{}
	for _, line := range strings.Split(vm, "\n") {
		parts := strings.SplitN(line, ":", 2)
		if len(parts) != 2 {
			continue
		}
		v := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(parts[1]), "."))
		if n, e := strconv.ParseFloat(v, 64); e == nil {
			values[strings.TrimSpace(parts[0])] = n
		}
	}
	free := values["Pages free"] + values["Pages speculative"] + values["Pages purgeable"]
	used := total - free*pageSize
	if used < 0 || used > total {
		return 0, false
	}
	return used / total * 100, true
}

func linuxMemoryValues() (map[string]float64, bool) {
	if runtime.GOOS != "linux" {
		return nil, false
	}
	file, err := os.Open("/proc/meminfo")
	if err != nil {
		return nil, false
	}
	defer file.Close()
	values := map[string]float64{}
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) >= 2 {
			values[strings.TrimSuffix(fields[0], ":")], _ = strconv.ParseFloat(fields[1], 64)
		}
	}
	return values, values["MemTotal"] > 0
}
