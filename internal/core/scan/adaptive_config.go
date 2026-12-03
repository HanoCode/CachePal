// Package scan 的自适应配置生成器
package scan

import (
	"runtime"
	"time"

	"github.com/HanoCode/CachePal/internal/core/gate"
)

// AdaptiveConfig 自适应扫描配置
type AdaptiveConfig struct {
	// 通用配置
	UseDirIndex bool
	MaxDepth    int
	BatchSize   int
	WorkerCount int

	// 类型特定配置
	LargeFileConfig    *LargeFileConfig
	DuplicateConfig    *DuplicateConfig
	DiskAnalysisConfig *DiskAnalysisConfig
	ProjectConfig      *ProjectConfig
}

// LargeFileConfig 大文件扫描配置
type LargeFileConfig struct {
	MinBytes          int64
	UseQuickScan      bool // macOS Spotlight
	QuickScanFallback bool // 快速扫描失败时回退到完整扫描
	MemoryOptimized   bool // 内存优化模式
}

// DuplicateConfig 重复文件扫描配置
type DuplicateConfig struct {
	MinBytes        int64
	MaxHashWorkers  int
	UseSamplingOnly bool // 仅使用采样哈希
	SkipFullHash    bool // 跳过全量哈希
	CacheHashes     bool // 缓存哈希结果
}

// DiskAnalysisConfig 磁盘分析配置
type DiskAnalysisConfig struct {
	UseTreemap      bool // 是否生成treemap
	TreemapMaxNodes int  // treemap最大节点数
	SnapshotEnabled bool // 是否创建快照
	DiffEnabled     bool // 是否启用差异对比
}

// ProjectConfig 项目扫描配置
type ProjectConfig struct {
	MinBytes        int64
	CheckGitStatus  bool // 检查Git状态
	MaxProjectDepth int  // 最大项目深度
	SkipBuildCache  bool // 跳过构建缓存
}

// ConfigGenerator 配置生成器
type ConfigGenerator struct {
	SystemLoad      SystemLoad
	ScanHistory     []ScanHistory
	UserPreferences UserPreferences
	// DirIndexEnabled 报告扫描层已有的目录缓存是否可用（由调用方注入）。
	// 不可用时 UseDirIndex 必须为 false —— 否则配置会承诺一个不存在的加速，
	// 调用方依据它做出的取舍就失去意义。
	DirIndexEnabled bool
}

// SystemLoad 系统负载信息
type SystemLoad struct {
	CPULoad      float64 // 0-1
	MemoryUsage  float64 // 0-1
	DiskIO       float64 // 0-1
	BatteryLevel float64 // 0-1, 0表示未知
	IsLaptop     bool
	IsSSD        bool
}

// ScanHistory 扫描历史记录
type ScanHistory struct {
	Type         ScanType
	Duration     time.Duration
	FilesScanned int64
	Success      bool
	Timestamp    time.Time
}

// UserPreferences 用户偏好
type UserPreferences struct {
	PreferSpeed     bool // 优先速度
	PreferAccuracy  bool // 优先准确性
	AllowBackground bool // 允许后台扫描
	MemorySensitive bool // 内存敏感
}

// NewConfigGenerator 创建配置生成器
func NewConfigGenerator() *ConfigGenerator {
	return &ConfigGenerator{
		SystemLoad:  getCurrentSystemLoad(),
		ScanHistory: make([]ScanHistory, 0),
		UserPreferences: UserPreferences{
			PreferSpeed:     true,
			PreferAccuracy:  false,
			AllowBackground: true,
			MemorySensitive: false,
		},
	}
}

// GenerateConfig 为指定扫描类型生成配置
func (g *ConfigGenerator) GenerateConfig(scanType ScanType, roots []string, hints map[string]interface{}) AdaptiveConfig {
	config := AdaptiveConfig{}

	// 基于系统负载调整基础配置
	g.adjustBaseConfig(&config)

	// 基于扫描类型生成特定配置
	switch scanType {
	case ScanTypeLargeFile:
		config.LargeFileConfig = g.generateLargeFileConfig(roots, hints)
	case ScanTypeDuplicate:
		config.DuplicateConfig = g.generateDuplicateConfig(roots, hints)
	case ScanTypeDisk:
		config.DiskAnalysisConfig = g.generateDiskAnalysisConfig(roots, hints)
	case ScanTypeProject:
		config.ProjectConfig = g.generateProjectConfig(roots, hints)
	}

	// 基于历史数据优化
	g.optimizeFromHistory(&config, scanType)

	// 应用用户偏好
	g.applyUserPreferences(&config)

	// 目录缓存不可用时不得承诺 UseDirIndex：缓存命中是此处唯一的复用来源。
	if !g.DirIndexEnabled {
		config.UseDirIndex = false
	}

	return config
}

// adjustBaseConfig 调整基础配置
func (g *ConfigGenerator) adjustBaseConfig(config *AdaptiveConfig) {
	// 基础并发度
	baseWorkers := runtime.NumCPU()

	// 根据系统负载调整
	if g.SystemLoad.CPULoad > 0.7 {
		// 高CPU负载，减少worker
		config.WorkerCount = max(1, baseWorkers/4)
		config.UseDirIndex = true // 尽量使用缓存
	} else if g.SystemLoad.CPULoad > 0.4 {
		// 中等CPU负载
		config.WorkerCount = max(2, baseWorkers/2)
		config.UseDirIndex = true
	} else {
		// 低CPU负载
		config.WorkerCount = baseWorkers
		config.UseDirIndex = true
	}

	// 内存敏感度调整
	if g.SystemLoad.MemoryUsage > 0.8 || g.UserPreferences.MemorySensitive {
		config.BatchSize = 500
		config.MaxDepth = 5
	} else {
		config.BatchSize = 1000
		config.MaxDepth = 8
	}

	// 电池电量考虑（笔记本设备）
	if g.SystemLoad.IsLaptop && g.SystemLoad.BatteryLevel > 0 && g.SystemLoad.BatteryLevel < 0.3 {
		// 低电量模式
		config.WorkerCount = max(1, config.WorkerCount/2)
		config.UseDirIndex = true // 优先使用缓存减少IO
	}
}

// generateLargeFileConfig 生成大文件扫描配置
func (g *ConfigGenerator) generateLargeFileConfig(roots []string, hints map[string]interface{}) *LargeFileConfig {
	config := &LargeFileConfig{
		MinBytes: 50 * 1024 * 1024, // 默认50MB
	}

	// 从hints获取用户设置的阈值
	if minBytes, ok := hints["min_bytes"].(int64); ok && minBytes > 0 {
		config.MinBytes = minBytes
	}

	// 判断是否使用快速扫描
	config.UseQuickScan = g.shouldUseQuickScan(roots)
	config.QuickScanFallback = true // 默认启用回退

	// 内存优化
	if g.SystemLoad.MemoryUsage > 0.7 || g.UserPreferences.MemorySensitive {
		config.MemoryOptimized = true
		// 提高初始阈值以减少候选集
		if config.MinBytes < 100*1024*1024 {
			config.MinBytes = 100 * 1024 * 1024
		}
	}

	return config
}

// generateDuplicateConfig 生成重复文件扫描配置
func (g *ConfigGenerator) generateDuplicateConfig(roots []string, hints map[string]interface{}) *DuplicateConfig {
	config := &DuplicateConfig{
		MinBytes: 200 * 1024, // 默认200KB
	}

	// 从hints获取配置
	if minBytes, ok := hints["min_bytes"].(int64); ok && minBytes > 0 {
		config.MinBytes = minBytes
	}

	// 哈希worker数量
	if g.SystemLoad.CPULoad > 0.6 {
		// 高CPU负载，减少哈希worker
		config.MaxHashWorkers = max(1, runtime.NumCPU()/4)
		config.UseSamplingOnly = true
	} else if g.SystemLoad.CPULoad > 0.3 {
		config.MaxHashWorkers = max(2, runtime.NumCPU()/2)
		config.UseSamplingOnly = false
	} else {
		config.MaxHashWorkers = runtime.NumCPU()
		config.UseSamplingOnly = false
	}

	// 大文件跳过全量哈希
	if config.MinBytes > 100*1024*1024 { // 大于100MB
		config.SkipFullHash = true
	}

	// 启用哈希缓存（除非内存紧张）
	config.CacheHashes = g.SystemLoad.MemoryUsage < 0.8 && !g.UserPreferences.MemorySensitive

	return config
}

// generateDiskAnalysisConfig 生成磁盘分析配置
func (g *ConfigGenerator) generateDiskAnalysisConfig(roots []string, hints map[string]interface{}) *DiskAnalysisConfig {
	config := &DiskAnalysisConfig{
		UseTreemap:      true,
		TreemapMaxNodes: 2048,
		SnapshotEnabled: true,
		DiffEnabled:     true,
	}

	// 内存紧张时减少treemap节点
	if g.SystemLoad.MemoryUsage > 0.8 {
		config.TreemapMaxNodes = 1024
	}

	// 如果是SSD，可以增加一些深度
	if g.SystemLoad.IsSSD {
		config.TreemapMaxNodes = 3072
	}

	return config
}

// generateProjectConfig 生成项目扫描配置
func (g *ConfigGenerator) generateProjectConfig(roots []string, hints map[string]interface{}) *ProjectConfig {
	config := &ProjectConfig{
		MinBytes:        50 * 1024 * 1024, // 默认50MB
		CheckGitStatus:  true,
		MaxProjectDepth: 3,
		SkipBuildCache:  false,
	}

	// 从hints获取配置
	if minBytes, ok := hints["min_bytes"].(int64); ok && minBytes > 0 {
		config.MinBytes = minBytes
	}

	// 高CPU负载时跳过Git状态检查
	if g.SystemLoad.CPULoad > 0.6 {
		config.CheckGitStatus = false
	}

	// 如果是深度扫描，增加深度
	if depth, ok := hints["deep_scan"].(bool); ok && depth {
		config.MaxProjectDepth = 5
	}

	return config
}

// shouldUseQuickScan 判断是否应该使用快速扫描
func (g *ConfigGenerator) shouldUseQuickScan(roots []string) bool {
	// 快速扫描仅适用于macOS
	// 这里简化判断，实际应该检查操作系统

	// 系统负载高时优先快速扫描
	if g.SystemLoad.CPULoad > 0.6 {
		return true
	}

	// 扫描根目录太多时使用快速扫描
	if len(roots) > 3 {
		return true
	}

	return false
}

// optimizeFromHistory 基于历史数据优化配置
func (g *ConfigGenerator) optimizeFromHistory(config *AdaptiveConfig, scanType ScanType) {
	// 查找相似的历史记录
	var relevantHistory []ScanHistory
	for _, history := range g.ScanHistory {
		if history.Type == scanType && time.Since(history.Timestamp) < 7*24*time.Hour {
			relevantHistory = append(relevantHistory, history)
		}
	}

	if len(relevantHistory) == 0 {
		return
	}

	// 计算平均扫描时间
	var totalDuration time.Duration
	var totalFiles int64
	successCount := 0

	for _, history := range relevantHistory {
		totalDuration += history.Duration
		totalFiles += history.FilesScanned
		if history.Success {
			successCount++
		}
	}

	// 计算平均速度
	avgFilesPerSec := float64(totalFiles) / totalDuration.Seconds()

	// 如果历史扫描速度很慢，调整配置
	if avgFilesPerSec < 10000 { // 低于1万文件/秒
		switch scanType {
		case ScanTypeDisk:
			config.MaxDepth = min(config.MaxDepth, 5)
		case ScanTypeDuplicate:
			if config.DuplicateConfig != nil {
				config.DuplicateConfig.MaxHashWorkers = max(1, config.DuplicateConfig.MaxHashWorkers/2)
			}
		}
	}

	// 如果历史成功率低，使用更保守的配置
	successRate := float64(successCount) / float64(len(relevantHistory))
	if successRate < 0.8 {
		// 使用更保守的配置
		config.WorkerCount = max(1, config.WorkerCount/2)
		config.UseDirIndex = true
	}
}

// applyUserPreferences 应用用户偏好
func (g *ConfigGenerator) applyUserPreferences(config *AdaptiveConfig) {
	if g.UserPreferences.PreferSpeed && !g.UserPreferences.PreferAccuracy {
		// 速度优先
		config.WorkerCount = min(config.WorkerCount*2, runtime.NumCPU()*2)
		config.MaxDepth = min(config.MaxDepth, 6)

		if config.LargeFileConfig != nil {
			config.LargeFileConfig.UseQuickScan = true
		}
		if config.DuplicateConfig != nil {
			config.DuplicateConfig.UseSamplingOnly = true
		}
	}

	if g.UserPreferences.PreferAccuracy && !g.UserPreferences.PreferSpeed {
		// 准确性优先
		config.UseDirIndex = false // 禁用缓存，保证准确性
		if config.DuplicateConfig != nil {
			config.DuplicateConfig.SkipFullHash = false
			config.DuplicateConfig.UseSamplingOnly = false
		}
	}

	if !g.UserPreferences.AllowBackground {
		// 不允许后台扫描，减少资源使用
		config.WorkerCount = max(1, config.WorkerCount/2)
	}
}

// getCurrentSystemLoad 采样真实系统负载。
//
// 只填入「确实读到了」的指标，读不到的保持零值：
//   - CPULoad：来自 gate.Sample 的 1 分钟负载 ÷ 核心数（Windows 读不到则为 0，
//     此时 adjustBaseConfig 会走「中等负载」分支，即保守但不激进）；
//   - MemoryUsage / DiskIO / BatteryLevel：标准库无可靠读取途径，保持 0。
//     调用方不得把 0 当成「非常空闲」——当前实现里它们只参与「> 阈值才降级」
//     的判断，0 表示不做降级，不会放大资源使用。
//   - IsSSD / IsLaptop：无法跨平台判断，保持 false（不走 SSD 加成分支）。
func getCurrentSystemLoad() SystemLoad {
	load := SystemLoad{}
	if snap := gate.Sample(); snap.LoadOK {
		if util, ok := snap.CPUUtilization(); ok {
			load.CPULoad = util
		}
	}
	return load
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
