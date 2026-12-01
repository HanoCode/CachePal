package sysstatus

import (
	"context"
	"sync"
	"time"
)

// 采样节奏与参考实现一致：状态每 2 秒刷新，电池系统查询较慢，60 秒才刷新一次。
const (
	sampleInterval      = 2 * time.Second
	batteryRefreshEvery = 60 * time.Second
	batteryFirstBudget  = 3 * time.Second
	batteryTimeout      = 10 * time.Second
)

// machineSampler 只被采样协程/互斥区使用，平台实现负责打开与释放原生句柄。
type machineSampler interface {
	Read(now time.Time) *MachineSample
	Close()
}

// Sampler 保存 CPU 计数与电池缓存，让每次 Snapshot 拿到的是真实增量而非开机均值。
type Sampler struct {
	mu sync.Mutex

	machine             machineSampler
	prevBusy, prevTotal uint64
	prevAt              time.Time
	lastUsage           float64

	battery        *BatteryStatus
	batteryAt      time.Time
	batteryReading bool
}

// NewSampler 创建采样器；机器读数不可用时 machine 为 nil，字段保持未知值。
func NewSampler() *Sampler {
	return &Sampler{machine: newMachineSampler()}
}

// MachineInfo 读取机器静态信息（型号、核数、显示器、SSD），不随采样变化。
func (s *Sampler) MachineInfo() MachineInfo {
	info := readMachineInfo()
	if info.Displays == nil {
		info.Displays = []DisplayInfo{}
	}
	return info
}

// Snapshot 返回一次完整读数。
func (s *Sampler) Snapshot() Sample {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now()
	elapsed := time.Since(s.prevAt)
	busy, total := cpuBusyTotal()
	usage := s.lastUsage
	if total > s.prevTotal && s.prevTotal > 0 && busy >= s.prevBusy && elapsed >= 200*time.Millisecond {
		usage = clampPct(float64(busy-s.prevBusy) / float64(total-s.prevTotal) * 100)
	}
	s.prevBusy, s.prevTotal, s.prevAt, s.lastUsage = busy, total, now, usage

	sample := Sample{
		CPU:       CPUStatus{Usage: usage},
		Memory:    readMemoryStatus(),
		Disk:      readDiskStat(),
		Battery:   s.currentBattery(now),
		UpdatedAt: now.Format(time.RFC3339),
	}
	l1, l5, l15 := readLoadAvg()
	sample.CPU.Load1, sample.CPU.Load5, sample.CPU.Load15 = l1, l5, l15
	if s.machine != nil {
		sample.Machine = s.machine.Read(now)
	}
	return sample
}

// currentBattery 在需要时同步跑一次系统查询；首读最多 3 秒，后续 10 秒，失败保留上次读数。
func (s *Sampler) currentBattery(now time.Time) *BatteryStatus {
	if s.battery != nil && now.Sub(s.batteryAt) < batteryRefreshEvery {
		return s.battery
	}
	if s.batteryReading {
		return s.battery
	}
	s.batteryReading = true
	defer func() { s.batteryReading = false }()

	budget := batteryTimeout
	if s.battery == nil {
		budget = batteryFirstBudget
	}
	ctx, cancel := context.WithTimeout(context.Background(), budget)
	defer cancel()
	if b := readBattery(ctx); b != nil {
		s.battery, s.batteryAt = b, now
	} else {
		s.batteryAt = now // 无电池（台式机）或读取失败时，等下一轮再试
	}
	return s.battery
}

// Close 释放机器读数打开的句柄。
func (s *Sampler) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.machine != nil {
		s.machine.Close()
		s.machine = nil
	}
}
