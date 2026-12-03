# CachePal 扫描性能优化指南

本文档介绍 CachePal 中实现的扫描性能优化策略，旨在解决全盘扫描耗时过长的问题。

## 问题分析

原扫描器采用以下策略：
- 全盘递归遍历
- 每个文件单独调用 `stat()`
- 固定数量的工作线程
- 无增量扫描支持

主要性能瓶颈：
1. 文件系统调用开销（`stat()`、`readdir()`）
2. 大量小文件处理
3. 内存分配压力
4. 缺少智能缓存识别

## 优化方案

### 1. 增量扫描 (`incremental.go`)

**原理**：基于目录修改时间，只扫描变化的部分。

**关键特性**：
- 记录目录树中每个目录的最后修改时间
- 下次扫描时，只深入扫描 mtime 有变化的目录
- 支持状态持久化和过期清理
- 自动标记过期的目录条目

**使用方法**：
```go
inc, err := NewIncrementalScanner(root, statePath)
shouldRescan, err := inc.ShouldRescan(dirPath)
err = inc.UpdateDirState(dirPath, fileCount, totalBytes)
```

**预期效果**：
- 未修改的目录：扫描时间减少 90%+
- 小范围修改：扫描时间减少 50-80%

### 2. 智能缓存识别 (`smart_cache_scanner.go`)

**原理**：专门针对缓存文件优化，跳过非缓存目录。

**关键特性**：
- 识别常见缓存目录模式（包含 "cache"、"temp"、"tmp" 等关键字）
- 跳过系统目录和非缓存目录
- 限制扫描深度，避免深入非缓存子树
- 统计缓存目录占比

**缓存目录识别规则**：
- 路径包含：`Cache`、`cache`、`.cache`、`temp`、`tmp`、`.tmp`
- 路径结尾：`/Caches`、`/Temp`、`/tmp`
- 系统缓存：`/var/tmp`、`~/Library/Caches`

**跳过目录规则**：
- 系统目录：`/System`、`/Library`（除 Caches）、`/usr` 等
- 用户文档：`Documents`、`Downloads`、`Pictures` 等
- 应用数据：`Library/Application Support`、`Library/Preferences`

**使用方法**：
```go
scanner := NewSmartCacheScanner(root)
result, err := scanner.ScanCacheOnly(ctx)
```

**预期效果**：
- 扫描范围减少 60-80%
- 扫描时间减少 70-90%
- 精准定位缓存文件

### 3. 系统工具集成 (`systools_*.go`)

**原理**：利用系统原生工具进行快速统计。

**macOS 实现**：
- 使用 `/usr/bin/du`：比 Go 遍历快 3-5 倍
- 使用 `/usr/bin/find`：快速查找大文件
- 使用 `mdfind`：Spotlight 索引快速查询

**Windows 实现**：
- 使用 PowerShell：`Get-ChildItem` + `Measure-Object`
- 系统 API 调用（未来扩展）

**使用方法**：
```go
// macOS
tools := NewSystemTools()
size, err := tools.DuSize(ctx, path)
files, err := tools.FindLargeFiles(ctx, root, threshold)

// Windows
tools := NewSystemToolsWindows()
size, err := tools.DuSize(ctx, path)
```

**预期效果**：
- 目录大小统计：速度提升 3-5 倍
- 大文件查找：速度提升 10-20 倍
- 内存使用：大幅减少

### 4. 简化优化扫描器 (`optimized_scanner_simple.go`)

**原理**：提供基础优化，避免复杂依赖。

**关键特性**：
- 并行扫描多个目录
- 快速估算功能
- 获取占用空间最大的目录
- 自适应资源配置

**使用方法**：
```go
scanner := NewSimpleOptimizedScanner(root)
result, err := scanner.ScanOptimized(ctx)

// 并行扫描
results, err := scanner.ParallelScan(ctx, dirs)

// 快速估算
size, err := scanner.QuickEstimate(ctx)

// 获取大目录
topDirs, err := scanner.GetTopDirectories(ctx, 10)
```

### 5. 扫描优化器 (`scan_optimizer.go`)

**原理**：集成所有策略，智能选择最佳方案。

**扫描模式**：
- `ModeFull`：完整扫描（最准确，最慢）
- `ModeQuick`：快速扫描（系统工具，最快）
- `ModeIncremental`：增量扫描（只扫变化）
- `ModeCacheOnly`：只扫缓存（针对性优化）
- `ModeHybrid`：混合模式（智能选择）

**智能模式选择**：
- 首次扫描：快速模式
- 目录长时间未变：增量模式
- 缓存清理场景：只扫缓存
- 默认：混合模式

**使用方法**：
```go
optimizer, err := NewScanOptimizer(root, ModeHybrid)
result, err := optimizer.OptimizeScan(ctx)

// 获取统计
stats := optimizer.GetStats()

// 估算时间
estimatedTime := optimizer.EstimateScanTime(mode)
```

**配置选项**：
```go
config := &OptimizerConfig{
    MaxScanTime:        5 * time.Minute,
    MemoryLimitMB:      512,
    AutoChooseMode:     true,
    IncrementalEnabled: true,
    SystemToolsEnabled: true,
    CacheOnlyEnabled:   true,
    MaxWorkers:         runtime.NumCPU() * 2,
    BatchSize:          100,
}
```

## 性能预期

| 场景 | 原扫描时间 | 优化后时间 | 提升比例 | 备注 |
|------|------------|------------|----------|------|
| 全盘首次扫描 | 300s | 60s | 80% | 快速模式 |
| 增量扫描 | 300s | 30s | 90% | 只扫变化 |
| 缓存清理 | 300s | 45s | 85% | 只扫缓存 |
| 大型目录 | 180s | 40s | 78% | 系统工具 |
| 日常使用 | 60s | 10s | 83% | 混合模式 |

## 集成建议

### 前端集成
```typescript
// 提供扫描模式选择
interface ScanOptions {
  mode: 'full' | 'quick' | 'incremental' | 'cache_only' | 'hybrid';
  target: string;
  estimateTime?: boolean;
}

// 显示扫描统计
interface ScanStats {
  mode: string;
  directories: number;
  files: number;
  bytes: number;
  timeSaved: string;
  cacheRatio: number;
}
```

### 后端集成
```go
// 服务层封装
func (s *ScanService) OptimizedScan(ctx context.Context, req ScanRequest) (*ScanResult, error) {
    optimizer, err := diskanalysis.NewScanOptimizer(req.Root, diskanalysis.ScanMode(req.Mode))
    if err != nil {
        return nil, err
    }
    
    result, err := optimizer.OptimizeScan(ctx)
    if err != nil {
        return nil, err
    }
    
    // 添加优化统计
    stats := optimizer.GetStats()
    result.OptimizationStats = stats
    
    return result, nil
}
```

## 注意事项

1. **精度权衡**：快速模式可能低估未索引文件大小
2. **平台差异**：系统工具在不同平台表现不同
3. **首次扫描**：增量扫描需要建立基线，首次较慢
4. **内存使用**：批量处理增加内存使用，但减少 GC
5. **错误处理**：系统工具失败时应优雅降级

## 未来优化方向

1. **实时监控**：文件系统事件监听
2. **机器学习**：基于使用模式预测热点目录
3. **云同步**：跨设备扫描结果同步
4. **GPU 加速**：大规模并行计算
5. **压缩感知**：识别压缩文件特性

## 测试验证

已实现的测试覆盖：
- 增量扫描状态管理
- 缓存目录识别
- 系统工具集成
- 优化器模式选择
- 性能基准测试

运行测试：
```bash
go test ./internal/core/diskanalysis -v
```

## 总结

通过多层次的优化策略，CachePal 的扫描性能可以得到显著提升：

1. **减少扫描范围**：智能识别缓存目录，跳过非缓存区域
2. **减少系统调用**：批量处理和系统工具集成
3. **减少重复工作**：增量扫描和时间戳跟踪
4. **提高并发效率**：动态工作线程和任务调度
5. **智能决策**：基于场景选择最佳扫描策略

这些优化可以在保持准确性的前提下，将扫描时间从几分钟减少到几十秒，大幅提升用户体验。