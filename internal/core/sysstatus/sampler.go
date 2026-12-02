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
	batteryTimeout      = 1500 * time.Millisecond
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
	info                MachineInfo // 静态机器信息（含 SSD）只在构造时读一次
	prevBusy, prevTotal uint64
	prevAt              time.Time
	lastUsage           float64

	battery        *BatteryStatus
	batteryAt      time.Time
	batteryReading bool
	batteryCancel  context.CancelFunc
	closed         bool
	lastSample     *Sample
	sampledAt      time.Time
}

// NewSampler 创建采样器；机器读数不可用时 machine 为 nil，字段保持未知值。
func NewSampler() *Sampler {
	return &Sampler{machine: newMachineSampler(), info: readMachineInfo()}
}

// MachineInfo 读取机器静态信息（型号、核数、显示器、SSD），不随采样变化。
func (s *Sampler) MachineInfo() MachineInfo {
	info := s.info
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
	if s.lastSample != nil && now.Sub(s.sampledAt) < sampleInterval {
		return *s.lastSample
	}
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
	sample.Health = healthScore(sample, s.info.SSD)
	s.lastSample, s.sampledAt = &sample, now
	return sample
}

// currentBattery 在锁内只调度查询；慢系统调用在锁外运行，失败保留上次读数。
func (s *Sampler) currentBattery(now time.Time) *BatteryStatus {
	if s.closed || s.batteryReading || (!s.batteryAt.IsZero() && now.Sub(s.batteryAt) < batteryRefreshEvery) {
		return s.battery
	}
	s.batteryReading = true
	ctx, cancel := context.WithTimeout(context.Background(), batteryTimeout)
	s.batteryCancel = cancel
	go func() {
		defer cancel()
		b := readBattery(ctx)
		s.mu.Lock()
		defer s.mu.Unlock()
		s.batteryReading = false
		s.batteryCancel = nil
		if s.closed {
			return
		}
		s.batteryAt = time.Now()
		if b != nil {
			s.battery = b
		}
	}()
	return s.battery
}

// Close 释放机器读数打开的句柄。
func (s *Sampler) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	if s.batteryCancel != nil {
		s.batteryCancel()
	}
	if s.machine != nil {
		s.machine.Close()
		s.machine = nil
	}
}
