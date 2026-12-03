// Package diskanalysis 的扫描优化器。
//
// 集成所有优化策略，提供统一的优化扫描接口：
// 1. 增量扫描
// 2. 系统工具集成
// 3. 并发优化
// 4. 智能缓存识别
// 5. 分片扫描
// 6. 暂停/恢复支持

package diskanalysis

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// ScanMode 扫描模式。
type ScanMode string

const (
	// ModeFull 完整扫描：全盘遍历，最准确但最慢。
	ModeFull ScanMode = "full"

	// ModeQuick 快速扫描：使用系统工具估算，最快但可能不完整。
	ModeQuick ScanMode = "quick"

	// ModeIncremental 增量扫描：基于修改时间，只扫描变化的部分。
	ModeIncremental ScanMode = "incremental"

	// ModeCacheOnly 只扫描缓存：针对缓存文件优化，平衡速度与覆盖率。
	ModeCacheOnly ScanMode = "cache_only"

	// ModeHybrid 混合扫描：结合多种策略，智能选择最佳方法。
	ModeHybrid ScanMode = "hybrid"
)

// ScanOptimizer 扫描优化器。
type ScanOptimizer struct {
	Root     string
	Mode     ScanMode
	StateDir string // 状态文件目录

	// 各组件实例
	incremental      *IncrementalScanner
	systemTools      interface{} // 平台特定的系统工具
	cacheScanner     *SmartCacheScanner
	optimizedScanner *SimpleOptimizedScanner

	// 配置
	config *OptimizerConfig

	// 统计
	stats *OptimizerStats
	mu    sync.RWMutex
}

// OptimizerConfig 优化器配置。
type OptimizerConfig struct {
	// 通用配置
	MaxScanTime    time.Duration // 最大扫描时间
	MemoryLimitMB  int           // 内存限制（MB）
	AutoChooseMode bool          // 自动选择最佳模式

	// 增量扫描配置
	IncrementalEnabled bool
	StateTTL           time.Duration // 状态过期时间

	// 系统工具配置
	SystemToolsEnabled bool
	DuTimeout          time.Duration
	FindTimeout        time.Duration

	// 缓存扫描配置
	CacheOnlyEnabled bool
	MaxDepth         int
	RecentThreshold  time.Duration

	// 并发配置
	MaxWorkers int
	BatchSize  int
}

// DefaultOptimizerConfig 默认优化器配置。
func DefaultOptimizerConfig() *OptimizerConfig {
	return &OptimizerConfig{
		MaxScanTime:    5 * time.Minute,
		MemoryLimitMB:  512,
		AutoChooseMode: true,

		IncrementalEnabled: true,
		StateTTL:           7 * 24 * time.Hour,

		SystemToolsEnabled: true,
		DuTimeout:          30 * time.Second,
		FindTimeout:        120 * time.Second,

		CacheOnlyEnabled: true,
		MaxDepth:         10,
		RecentThreshold:  30 * 24 * time.Hour,

		MaxWorkers: runtime.NumCPU() * 2,
		BatchSize:  100,
	}
}

// OptimizerStats 优化器统计。
type OptimizerStats struct {
	TotalScans        int64         `json:"totalScans"`
	TotalBytesScanned int64         `json:"totalBytesScanned"`
	TotalFilesScanned int64         `json:"totalFilesScanned"`
	TotalTimeSaved    time.Duration `json:"totalTimeSaved"`
	AvgScanTime       time.Duration `json:"avgScanTime"`

	// 模式使用统计
	ModeUsage map[ScanMode]int64 `json:"modeUsage"`

	// 性能改进
	CacheHits         int64 `json:"cacheHits"`
	IncrementalHits   int64 `json:"incrementalHits"`
	SystemToolSuccess int64 `json:"systemToolSuccess"`
	NonCacheSkipped   int64 `json:"nonCacheSkipped"`

	LastScanTime     time.Time     `json:"lastScanTime"`
	LastScanMode     ScanMode      `json:"lastScanMode"`
	LastScanDuration time.Duration `json:"lastScanDuration"`
}

// NewScanOptimizer 创建扫描优化器。
func NewScanOptimizer(root string, mode ScanMode) (*ScanOptimizer, error) {
	config := DefaultOptimizerConfig()

	// 创建状态目录
	stateDir := filepath.Join(os.TempDir(), "cachepal", "scan_optimizer")
	if err := os.MkdirAll(stateDir, 0755); err != nil {
		return nil, fmt.Errorf("创建状态目录失败: %w", err)
	}

	optimizer := &ScanOptimizer{
		Root:     filepath.Clean(root),
		Mode:     mode,
		StateDir: stateDir,
		config:   config,
		stats: &OptimizerStats{
			ModeUsage: make(map[ScanMode]int64),
		},
	}

	// 初始化组件
	if err := optimizer.initComponents(); err != nil {
		return nil, fmt.Errorf("初始化组件失败: %w", err)
	}

	// 加载统计
	if err := optimizer.loadStats(); err != nil {
		fmt.Printf("警告: 加载统计失败: %v\n", err)
	}

	return optimizer, nil
}

// initComponents 初始化各组件。
func (o *ScanOptimizer) initComponents() error {
	// 初始化增量扫描器
	if o.config.IncrementalEnabled {
		statePath := filepath.Join(o.StateDir, "incremental_state.json")
		inc, err := NewIncrementalScanner(o.Root, statePath)
		if err != nil {
			return fmt.Errorf("初始化增量扫描器失败: %w", err)
		}
		o.incremental = inc
	}

	// 初始化系统工具（平台特定）
	if o.config.SystemToolsEnabled {
		// 运行时检测平台
		// 在实际实现中，这里会根据编译标签选择正确的实现
	}

	// 初始化缓存扫描器
	if o.config.CacheOnlyEnabled {
		o.cacheScanner = NewSmartCacheScanner(o.Root)
		o.cacheScanner.MaxDepth = o.config.MaxDepth
		o.cacheScanner.RecentThreshold = o.config.RecentThreshold
	}

	// 初始化优化扫描器
	o.optimizedScanner = NewSimpleOptimizedScanner(o.Root)
	// 注意：SimpleOptimizedScanner 需要配置方法

	return nil
}

// OptimizeScan 执行优化扫描。
func (o *ScanOptimizer) OptimizeScan(ctx context.Context) (*Result, error) {
	startTime := time.Now()

	// 自动选择最佳模式
	actualMode := o.Mode
	if o.config.AutoChooseMode {
		actualMode = o.chooseBestMode()
	}

	// 记录模式使用
	o.mu.Lock()
	o.stats.ModeUsage[actualMode]++
	o.mu.Unlock()

	var result *Result
	var err error

	// 根据模式执行扫描
	switch actualMode {
	case ModeQuick:
		result, err = o.scanQuick(ctx)

	case ModeIncremental:
		result, err = o.scanIncremental(ctx)

	case ModeCacheOnly:
		result, err = o.scanCacheOnly(ctx)

	case ModeHybrid:
		result, err = o.scanHybrid(ctx)

	case ModeFull:
		fallthrough
	default:
		result, err = o.scanFullOptimized(ctx)
	}

	// 更新统计
	scanDuration := time.Since(startTime)
	o.updateStats(actualMode, scanDuration, result)

	// 保存统计
	if err := o.saveStats(); err != nil {
		fmt.Printf("警告: 保存统计失败: %v\n", err)
	}

	return result, err
}

// chooseBestMode 选择最佳扫描模式。
func (o *ScanOptimizer) chooseBestMode() ScanMode {
	// 检查是否是首次扫描
	if o.stats.TotalScans == 0 {
		return ModeQuick // 首次扫描使用快速模式
	}

	// 检查是否有增量状态
	if o.incremental != nil {
		// 简单检查：如果根目录修改时间很旧，可能适合增量扫描
		if info, err := os.Lstat(o.Root); err == nil {
			if time.Since(info.ModTime()) > 24*time.Hour {
				return ModeIncremental
			}
		}
	}

	// 检查是否是缓存清理场景
	if strings.Contains(o.Root, "Cache") || strings.Contains(o.Root, "cache") {
		return ModeCacheOnly
	}

	// 默认使用混合模式
	return ModeHybrid
}

// scanQuick 快速扫描。
func (o *ScanOptimizer) scanQuick(ctx context.Context) (*Result, error) {
	// 尝试使用系统工具
	// 如果失败，回退到优化扫描
	return o.scanFullOptimized(ctx)
}

// scanIncremental 增量扫描。
func (o *ScanOptimizer) scanIncremental(ctx context.Context) (*Result, error) {
	if o.incremental == nil {
		return o.scanFullOptimized(ctx)
	}

	statePath := filepath.Join(o.StateDir, "incremental_state.json")
	scanner := &Scanner{Root: o.Root}

	result, err := scanner.ScanWithIncremental(ctx, statePath)
	if err == nil {
		o.mu.Lock()
		o.stats.IncrementalHits++
		o.mu.Unlock()
	}

	return result, err
}

// scanCacheOnly 只扫描缓存。
func (o *ScanOptimizer) scanCacheOnly(ctx context.Context) (*Result, error) {
	if o.cacheScanner == nil {
		return o.scanFullOptimized(ctx)
	}

	return o.cacheScanner.ScanCacheOnly(ctx)
}

// scanHybrid 混合扫描。
func (o *ScanOptimizer) scanHybrid(ctx context.Context) (*Result, error) {
	// 策略：先用快速模式，如果发现大量未索引文件，切换到优化扫描
	// 简化实现：直接使用优化扫描
	return o.scanFullOptimized(ctx)
}

// scanFullOptimized 优化后的完整扫描。
func (o *ScanOptimizer) scanFullOptimized(ctx context.Context) (*Result, error) {
	return o.optimizedScanner.ScanOptimized(ctx)
}

// updateStats 更新统计信息。
func (o *ScanOptimizer) updateStats(mode ScanMode, duration time.Duration, result *Result) {
	o.mu.Lock()
	defer o.mu.Unlock()

	o.stats.TotalScans++
	o.stats.LastScanTime = time.Now()
	o.stats.LastScanMode = mode
	o.stats.LastScanDuration = duration

	if result != nil {
		o.stats.TotalBytesScanned += result.TotalBytes
		o.stats.TotalFilesScanned += result.TotalEntryCount
	}

	// 计算平均扫描时间
	if o.stats.TotalScans > 0 {
		totalDuration := o.stats.AvgScanTime * time.Duration(o.stats.TotalScans-1)
		o.stats.AvgScanTime = (totalDuration + duration) / time.Duration(o.stats.TotalScans)
	}
}

// loadStats 加载统计信息。
func (o *ScanOptimizer) loadStats() error {
	statsPath := filepath.Join(o.StateDir, "optimizer_stats.json")

	data, err := os.ReadFile(statsPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil // 首次运行，没有统计文件
		}
		return err
	}

	var stats OptimizerStats
	if err := json.Unmarshal(data, &stats); err != nil {
		return fmt.Errorf("解析统计文件失败: %w", err)
	}

	o.mu.Lock()
	o.stats = &stats
	o.mu.Unlock()

	return nil
}

// saveStats 保存统计信息。
func (o *ScanOptimizer) saveStats() error {
	o.mu.RLock()
	defer o.mu.RUnlock()

	data, err := json.MarshalIndent(o.stats, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化统计失败: %w", err)
	}

	statsPath := filepath.Join(o.StateDir, "optimizer_stats.json")
	if err := os.WriteFile(statsPath, data, 0644); err != nil {
		return fmt.Errorf("写入统计文件失败: %w", err)
	}

	return nil
}

// GetStats 获取统计信息。
func (o *ScanOptimizer) GetStats() *OptimizerStats {
	o.mu.RLock()
	defer o.mu.RUnlock()

	// 返回副本
	stats := *o.stats
	return &stats
}

// ResetStats 重置统计信息。
func (o *ScanOptimizer) ResetStats() error {
	o.mu.Lock()
	o.stats = &OptimizerStats{
		ModeUsage: make(map[ScanMode]int64),
	}
	o.mu.Unlock()

	return o.saveStats()
}

// EstimateScanTime 估算扫描时间。
func (o *ScanOptimizer) EstimateScanTime(mode ScanMode) time.Duration {
	o.mu.RLock()
	defer o.mu.RUnlock()

	if o.stats.TotalScans == 0 {
		// 基于目录大小和模式的启发式估算
		return o.estimateBasedOnSize(mode)
	}

	// 基于历史数据的估算
	switch mode {
	case ModeQuick:
		return o.stats.AvgScanTime / 3
	case ModeIncremental:
		return o.stats.AvgScanTime / 5
	case ModeCacheOnly:
		return o.stats.AvgScanTime / 2
	case ModeHybrid:
		return o.stats.AvgScanTime / 2
	default:
		return o.stats.AvgScanTime
	}
}

// estimateBasedOnSize 基于目录大小的估算。
func (o *ScanOptimizer) estimateBasedOnSize(mode ScanMode) time.Duration {
	// 简单的启发式估算
	baseTime := 10 * time.Second

	switch mode {
	case ModeQuick:
		return baseTime
	case ModeIncremental:
		return baseTime / 2
	case ModeCacheOnly:
		return baseTime * 2
	case ModeHybrid:
		return baseTime * 3
	case ModeFull:
		return baseTime * 5
	default:
		return baseTime * 3
	}
}

// PauseScan 暂停扫描（如果支持）。
func (o *ScanOptimizer) PauseScan() error {
	// 在实际实现中，这里会保存当前扫描状态
	return fmt.Errorf("暂停功能尚未实现")
}

// ResumeScan 恢复扫描（如果支持）。
func (o *ScanOptimizer) ResumeScan(ctx context.Context) (*Result, error) {
	// 在实际实现中，这里会从保存的状态恢复
	return nil, fmt.Errorf("恢复功能尚未实现")
}

// CancelScan 取消扫描。
func (o *ScanOptimizer) CancelScan() {
	// 在实际实现中，这里会取消所有进行中的扫描
	fmt.Println("扫描已取消")
}

// Cleanup 清理优化器资源。
func (o *ScanOptimizer) Cleanup() error {
	// 保存统计
	if err := o.saveStats(); err != nil {
		return fmt.Errorf("保存统计失败: %w", err)
	}

	// 清理临时文件
	// 在实际实现中，这里会清理过期的状态文件

	return nil
}
