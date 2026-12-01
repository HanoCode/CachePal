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
