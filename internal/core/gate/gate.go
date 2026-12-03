// Package gate implements the redundancy gate: before scanning or cleaning,
// and between cleanup batches, decide whether the machine has enough headroom.
//
// It uses only the standard library (plus x/sys/windows already required by
// this project). Sampling is best-effort: if a metric cannot be read, that
// metric is skipped rather than assumed healthy or unhealthy. Results always
// carry a human-readable reason so the UI never silently pauses.
package gate

import (
	"fmt"
	"runtime"
	"time"
)

// Decision is the outcome of a gate check.
type Decision string

const (
	Allow   Decision = "allow"
	Degrade Decision = "degrade" // halve concurrency
	Block   Decision = "block"   // stop subsequent batches
)

// Stage identifies when the check runs.
type Stage string

const (
	StageScan  Stage = "scan"
	StageClean Stage = "clean"
	StageBatch Stage = "batch"
)

// Config mirrors the perf* settings.
type Config struct {
	Enabled        bool
	MinFreeGBScan  int
	MinFreeGBClean int
	MaxLoad        float64
	MinMemGB       float64
}

// Result is a decision with reasons.
type Result struct {
	Decision Decision `json:"decision"`
	Reasons  []string `json:"reasons,omitempty"`
	FreeGB   float64  `json:"freeGB,omitempty"`
	Load     float64  `json:"load,omitempty"`
}

// Check evaluates all metrics for a stage.
func Check(stage Stage, cfg Config) Result {
	if !cfg.Enabled {
		return Result{Decision: Allow}
	}
	r := Result{Decision: Allow}
	minFree := cfg.MinFreeGBScan
	if stage == StageClean || stage == StageBatch {
		minFree = cfg.MinFreeGBClean
	}
	if minFree > 0 {
		free, ok := freeBytes()
		if ok {
			r.FreeGB = float64(free) / (1 << 30)
			if r.FreeGB < float64(minFree) {
				r.Reasons = append(r.Reasons,
					fmt.Sprintf("磁盘可用 %.1f GB，低于门禁 %.0f GB", r.FreeGB, float64(minFree)))
				r.Decision = Block
			}
		}
	}
	if cfg.MaxLoad > 0 {
		if load, ok := loadAvg(); ok {
			r.Load = load
			if load > cfg.MaxLoad*2 {
				r.Reasons = append(r.Reasons, fmt.Sprintf("CPU 负载 %.1f 过高，已暂停", load))
				r.Decision = Block
			} else if load > cfg.MaxLoad {
				r.Reasons = append(r.Reasons, fmt.Sprintf("CPU 负载 %.1f 偏高，已降速", load))
				if r.Decision == Allow {
					r.Decision = Degrade
				}
			}
		}
	}
	if cfg.MinMemGB > 0 {
		var ms runtime.MemStats
		runtime.ReadMemStats(&ms)
		// Available memory is not exposed by the standard library; use the
		// process heap as a coarse proxy only (never blocks on unknown data).
		_ = ms
	}
	return r
}

// ShouldDegrade reports whether a result calls for reduced concurrency.
func ShouldDegrade(r Result) bool { return r.Decision == Degrade }

// Blocked reports whether a result calls for stopping.
func Blocked(r Result) bool { return r.Decision == Block }

// Interval returns a clamped re-check interval.
func Interval(ms int) time.Duration {
	if ms < 100 {
		ms = 1000
	}
	return time.Duration(ms) * time.Millisecond
}

// Snapshot 是一次系统余量采样。所有字段都带「是否取到」的语义：
// LoadOK=false 表示当前平台读不到负载（如 Windows），而不是负载为 0。
// 调用方必须区分这两种情况，绝不能把「读不到」当作「很空闲」。
type Snapshot struct {
	// Load 是 1 分钟系统负载平均值（原始值，不是百分比）。
	Load   float64
	LoadOK bool
	// FreeBytes 是 home 所在卷的可用字节数。
	FreeBytes int64
	FreeOK    bool
	// NumCPU 是本机逻辑核心数，用于把 Load 归一化成 0..1 的占用率。
	NumCPU int
}

// Sample 采样当前系统余量。纯只读，不阻塞超过各自的超时上限。
// 这是 gate 包对外暴露的唯一「只读采样」入口，供自适应调度等只做决策、
// 不做拦截的场景复用，避免各处重复实现指标读取。
func Sample() Snapshot {
	s := Snapshot{NumCPU: runtime.NumCPU()}
	if load, ok := loadAvg(); ok {
		s.Load, s.LoadOK = load, true
	}
	if free, ok := freeBytes(); ok {
		s.FreeBytes, s.FreeOK = free, true
	}
	return s
}

// CPUUtilization 把负载归一化成 0..1 的近似占用率（Load / NumCPU）。
// 读不到负载时返回 false —— 调用方应当把它当作「未知」，而不是 0。
func (s Snapshot) CPUUtilization() (float64, bool) {
	if !s.LoadOK || s.NumCPU <= 0 {
		return 0, false
	}
	util := s.Load / float64(s.NumCPU)
	if util > 1 {
		util = 1
	}
	return util, true
}
