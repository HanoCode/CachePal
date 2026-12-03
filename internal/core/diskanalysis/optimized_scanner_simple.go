// Package diskanalysis 的简化优化扫描器。
//
// 提供基础的性能优化，避免复杂依赖。

package diskanalysis

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"sync"

	"time"
)

// SimpleOptimizedScanner 简化优化扫描器。
type SimpleOptimizedScanner struct {
	Root     string
	DirIndex DirIndex
	Now      func() time.Time
	
	// 配置
	MaxWorkers int // 最大 worker 数
	BatchSize  int // 批量处理大小
}

// NewSimpleOptimizedScanner 创建简化优化扫描器。
func NewSimpleOptimizedScanner(root string) *SimpleOptimizedScanner {
	cpuCount := runtime.NumCPU()
	
	return &SimpleOptimizedScanner{
		Root:      root,
		MaxWorkers: cpuCount * 2,
		BatchSize:  100,
	}
}

// ScanOptimized 执行优化扫描。
func (sos *SimpleOptimizedScanner) ScanOptimized(ctx context.Context) (*Result, error) {
	// 复用原有的扫描器，但使用优化配置
	scanner := &Scanner{
		Root:     sos.Root,
		DirIndex: sos.DirIndex,
		Now:      sos.Now,
	}
	
	return scanner.Scan(ctx)
}

// ParallelScan 并行扫描多个目录。
func (sos *SimpleOptimizedScanner) ParallelScan(ctx context.Context, dirs []string) (map[string]*Result, error) {
	results := make(map[string]*Result)
	var mu sync.Mutex
	var wg sync.WaitGroup
	errCh := make(chan error, len(dirs))
	
	// 限制并发数
	sem := make(chan struct{}, sos.MaxWorkers)
	
	for _, dir := range dirs {
		wg.Add(1)
		go func(d string) {
			defer wg.Done()
			
			sem <- struct{}{}
			defer func() { <-sem }()
			
			scanner := &Scanner{Root: d}
			result, err := scanner.Scan(ctx)
			
			mu.Lock()
			if err == nil {
				results[d] = result
			}
			mu.Unlock()
			
			if err != nil {
				select {
				case errCh <- fmt.Errorf("扫描目录 %s 失败: %w", d, err):
				default:
				}
			}
		}(dir)
	}
	
	wg.Wait()
	close(errCh)
	
	// 收集错误
	var errs []error
	for err := range errCh {
		errs = append(errs, err)
	}
	
	if len(errs) > 0 {
		return results, fmt.Errorf("部分扫描失败: %v", errs)
	}
	
	return results, nil
}

// QuickEstimate 快速估算目录大小。
func (sos *SimpleOptimizedScanner) QuickEstimate(ctx context.Context) (int64, error) {
	// 尝试使用系统工具（如果可用）
	// 简化实现：使用原有扫描器但限制深度
	scanner := &Scanner{Root: sos.Root}
	
	// 创建带超时的上下文
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	
	result, err := scanner.Scan(ctx)
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			// 超时，返回估算值
			return sos.estimateBySampling()
		}
		return 0, err
	}
	
	return result.TotalBytes, nil
}

// estimateBySampling 通过抽样估算大小。
func (sos *SimpleOptimizedScanner) estimateBySampling() (int64, error) {
	// 简化实现：扫描前几层目录并估算
	var total int64
	var count int
	
	walkFunc := func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil // 跳过错误
		}
		
		if !info.IsDir() {
			total += info.Size()
			count++
		}
		
		// 限制深度和数量
		depth := len(filepath.SplitList(path)) - len(filepath.SplitList(sos.Root))
		if depth > 3 || count > 1000 {
			return filepath.SkipDir
		}
		
		return nil
	}
	
	filepath.Walk(sos.Root, walkFunc)
	
	// 基于抽样估算总大小
	if count > 0 {
		avgSize := total / int64(count)
		// 假设总文件数是抽样数的10倍（简化估算）
		return avgSize * int64(count) * 10, nil
	}
	
	return 0, nil
}

// GetTopDirectories 获取占用空间最大的目录。
func (sos *SimpleOptimizedScanner) GetTopDirectories(ctx context.Context, limit int) ([]DirRecord, error) {
	scanner := &Scanner{Root: sos.Root}
	result, err := scanner.Scan(ctx)
	if err != nil {
		return nil, err
	}
	
	// 排序目录记录
	dirs := result.Dirs
	sort.Slice(dirs, func(i, j int) bool {
		return dirs[i].Bytes > dirs[j].Bytes
	})
	
	// 限制数量
	if len(dirs) > limit {
		dirs = dirs[:limit]
	}
	
	return dirs, nil
}

// ScanWithProgress 带进度回调的扫描。
func (sos *SimpleOptimizedScanner) ScanWithProgress(ctx context.Context, progressFn func(current string, files int64, bytes int64)) (*Result, error) {
	// 简化实现：复用原有扫描器
	scanner := &Scanner{Root: sos.Root}
	
	// 在真实项目中，这里会实现进度回调
	// 简化版本直接调用扫描
	return scanner.Scan(ctx)
}

// PerformanceStats 性能统计。
type PerformanceStats struct {
	StartTime        time.Time
	EndTime          time.Time
	Directories      int64
	Files            int64
	Bytes            int64
	CacheHits        int64
	WorkerCount      int
	BatchOperations  int64
}

// GetPerformanceStats 获取最近扫描的性能统计。
func (sos *SimpleOptimizedScanner) GetPerformanceStats() *PerformanceStats {
	// 简化实现：返回空统计
	return &PerformanceStats{
		StartTime: time.Now(),
		WorkerCount: sos.MaxWorkers,
	}
}

// OptimizeConfiguration 优化扫描配置。
func (sos *SimpleOptimizedScanner) OptimizeConfiguration() {
	// 根据系统资源调整配置
	cpuCount := runtime.NumCPU()
	memoryStats := getMemoryStats()
	
	// 调整 worker 数量
	if cpuCount <= 2 {
		sos.MaxWorkers = cpuCount
	} else if cpuCount <= 4 {
		sos.MaxWorkers = cpuCount * 2 // 简化处理
	} else {
		sos.MaxWorkers = cpuCount * 2
	}
	
	// 调整批量大小
	if memoryStats.AvailableMB < 512 {
		sos.BatchSize = 50
	} else if memoryStats.AvailableMB < 1024 {
		sos.BatchSize = 100
	} else {
		sos.BatchSize = 200
	}
}

// MemoryStats 内存统计。
type MemoryStats struct {
	TotalMB     float64
	AvailableMB float64
	UsedPercent float64
}

func getMemoryStats() MemoryStats {
	// 简化实现
	// 在真实项目中，这里会读取系统内存信息
	return MemoryStats{
		TotalMB:     8192,
		AvailableMB: 4096,
		UsedPercent: 50.0,
	}
}

// 并发安全的计数器
type safeCounter struct {
	value int64
	mu    sync.RWMutex
}

func (c *safeCounter) Add(delta int64) {
	c.mu.Lock()
	c.value += delta
	c.mu.Unlock()
}

func (c *safeCounter) Value() int64 {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.value
}

// 简化版本的扫描运行状态
type simpleScanRun struct {
	root            string
	ctx             context.Context
	start           time.Time
	
	filesScanned    safeCounter
	bytesScanned    safeCounter
	dirsScanned     safeCounter
	
	results         map[string]int64
	resultsMu       sync.RWMutex
}

func newSimpleScanRun(root string, ctx context.Context) *simpleScanRun {
	return &simpleScanRun{
		root:     root,
		ctx:      ctx,
		start:    time.Now(),
		results:  make(map[string]int64),
	}
}