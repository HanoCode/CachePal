// Package scan 的优化扩展，提供智能扫描策略选择
package scan

import (
	"context"
	"runtime"
	"sync"
	"time"
)

// ScanOptimizer 根据系统状态和扫描目标智能选择最优策略
type ScanOptimizer struct {
	mu sync.Mutex
	// 历史性能数据：路径 -> 扫描时间
	history map[string]time.Duration
	// 文件数量统计：路径 -> 文件数量
	fileCounts map[string]int64
}

// NewScanOptimizer 创建扫描优化器
func NewScanOptimizer() *ScanOptimizer {
	return &ScanOptimizer{
		history:    make(map[string]time.Duration),
		fileCounts: make(map[string]int64),
	}
}

// ScanStrategy 定义扫描策略
type ScanStrategy struct {
	// 模式：full, quick, hybrid
	Mode string
	// 是否使用目录缓存
	UseDirIndex bool
	// 并发worker数量
	WorkerCount int
	// 批次大小（用于批量处理）
	BatchSize int
	// 扫描深度限制
	MaxDepth int
}

// RecommendStrategy 根据参数推荐最优扫描策略
func (o *ScanOptimizer) RecommendStrategy(ctx context.Context, roots []string, minBytes int64) ScanStrategy {
	strategy := ScanStrategy{
		Mode:        "hybrid",
		UseDirIndex: true,
		WorkerCount: optimalWorkerCount(),
		BatchSize:   1000,
		MaxDepth:    8,
	}

	// macOS 上对于大文件扫描优先考虑快速模式
	if runtime.GOOS == "darwin" && len(roots) == 1 {
		// 如果扫描根目录已知且文件数量巨大，建议快速扫描
		if count, ok := o.fileCounts[roots[0]]; ok && count > 1000000 {
			strategy.Mode = "quick"
		}
	}

	// 如果阈值很大（>1GB），可以使用更激进的优化
	if minBytes > 1<<30 {
		strategy.BatchSize = 500
		strategy.MaxDepth = 6
	}

	return strategy
}

// optimalWorkerCount 计算最优的worker数量
func optimalWorkerCount() int {
	cpus := runtime.NumCPU()

	// 根据CPU核心数动态调整
	switch {
	case cpus <= 2:
		return 2
	case cpus <= 4:
		return 4
	case cpus <= 8:
		return 6
	default:
		return 8
	}
}

// RecordPerformance 记录扫描性能数据
func (o *ScanOptimizer) RecordPerformance(path string, duration time.Duration, fileCount int64) {
	o.mu.Lock()
	defer o.mu.Unlock()

	o.history[path] = duration
	if fileCount > 0 {
		o.fileCounts[path] = fileCount
	}

	// 保持历史数据大小
	if len(o.history) > 1000 {
		// 简单策略：删除最旧的条目
		for k := range o.history {
			delete(o.history, k)
			break
		}
	}
}

// EstimateScanTime 估算扫描时间
func (o *ScanOptimizer) EstimateScanTime(path string) (time.Duration, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()

	if duration, ok := o.history[path]; ok {
		return duration, true
	}

	// 基于文件数量估算
	if count, ok := o.fileCounts[path]; ok {
		// 经验公式：每10万文件约1秒（SSD）
		estimated := time.Duration(count/100000) * time.Second
		if estimated < 2*time.Second {
			estimated = 2 * time.Second
		}
		return estimated, true
	}

	return 0, false
}
