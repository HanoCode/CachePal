package services

import (
	"encoding/json"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/HanoCode/CachePal/internal/core/ai"
)

// AICacheService AI分析缓存服务
type AICacheService struct {
	mu      sync.RWMutex
	caches  map[string]*AnalysisCache // key: cacheType
	stats   *CacheStatistics
	cleanup *CleanupScheduler
}

// AnalysisCache 分析缓存
type AnalysisCache struct {
	mu        sync.RWMutex
	items     map[string]*CacheItem
	maxSize   int
	ttl       time.Duration
	hits      int64
	misses    int64
	evictions int64
}

// CacheItem 缓存项
type CacheItem struct {
	key        string
	value      *ai.AnalysisResult
	size       int // 估计大小（字节）
	createdAt  time.Time
	accessedAt time.Time
	hits       int
	priority   float64 // 优先级得分
	index      int     // 在堆中的索引
}

// CacheStatistics 缓存统计
type CacheStatistics struct {
	mu          sync.RWMutex
	totalCaches int
	totalItems  int
	totalSize   int64 // 字节
	hits        int64
	misses      int64
	evictions   int64
	hitRate     float64
}

// CleanupScheduler 清理调度器
type CleanupScheduler struct {
	mu       sync.Mutex
	ticker   *time.Ticker
	stopChan chan struct{}
}

// CacheConfig 缓存配置
type CacheConfig struct {
	MaxSize         int           // 最大缓存项数
	TTL             time.Duration // 缓存生存时间
	CleanupInterval time.Duration // 清理间隔
	EvictionPolicy  string        // 淘汰策略：lru/lfu/size
	Compression     bool          // 是否压缩
}

// NewAICacheService 创建AI缓存服务
func NewAICacheService() *AICacheService {
	service := &AICacheService{
		caches: make(map[string]*AnalysisCache),
		stats:  &CacheStatistics{},
		cleanup: &CleanupScheduler{
			stopChan: make(chan struct{}),
		},
	}

	// 初始化默认缓存
	service.initDefaultCaches()

	// 启动清理调度器
	service.startCleanupScheduler()

	return service
}

// initDefaultCaches 初始化默认缓存
func (s *AICacheService) initDefaultCaches() {
	defaultConfigs := map[string]CacheConfig{
		"cache_analysis": {
			MaxSize:         100,
			TTL:             time.Hour,
			CleanupInterval: 5 * time.Minute,
			EvictionPolicy:  "lru",
			Compression:     false,
		},
		"memory_analysis": {
			MaxSize:         50,
			TTL:             15 * time.Minute,
			CleanupInterval: 2 * time.Minute,
			EvictionPolicy:  "lru",
			Compression:     false,
		},
		"performance_analysis": {
			MaxSize:         30,
			TTL:             10 * time.Minute,
			CleanupInterval: time.Minute,
			EvictionPolicy:  "lfu",
			Compression:     true,
		},
		"security_analysis": {
			MaxSize:         20,
			TTL:             30 * time.Minute,
			CleanupInterval: 5 * time.Minute,
			EvictionPolicy:  "size",
			Compression:     true,
		},
	}

	for cacheType, config := range defaultConfigs {
		s.CreateCache(cacheType, config)
	}
}

// CreateCache 创建缓存
func (s *AICacheService) CreateCache(cacheType string, config CacheConfig) *AnalysisCache {
	s.mu.Lock()
	defer s.mu.Unlock()

	cache := &AnalysisCache{
		items:   make(map[string]*CacheItem),
		maxSize: config.MaxSize,
		ttl:     config.TTL,
	}

	s.caches[cacheType] = cache
	s.stats.mu.Lock()
	s.stats.totalCaches++
	s.stats.mu.Unlock()

	log.Printf("已创建缓存: %s, 配置: %+v", cacheType, config)
	return cache
}

// Get 获取缓存项
func (s *AICacheService) Get(cacheType, key string) (*ai.AnalysisResult, bool) {
	s.mu.RLock()
	cache, exists := s.caches[cacheType]
	s.mu.RUnlock()

	if !exists {
		s.stats.recordMiss()
		return nil, false
	}

	return cache.Get(key)
}

// Set 设置缓存项
func (s *AICacheService) Set(cacheType, key string, value *ai.AnalysisResult) error {
	s.mu.RLock()
	cache, exists := s.caches[cacheType]
	s.mu.RUnlock()

	if !exists {
		// 如果缓存不存在，使用默认配置创建
		cache = s.CreateCache(cacheType, CacheConfig{
			MaxSize:         50,
			TTL:             time.Hour,
			CleanupInterval: 5 * time.Minute,
			EvictionPolicy:  "lru",
			Compression:     false,
		})
	}

	return cache.Set(key, value)
}

// Delete 删除缓存项
func (s *AICacheService) Delete(cacheType, key string) {
	s.mu.RLock()
	cache, exists := s.caches[cacheType]
	s.mu.RUnlock()

	if exists {
		cache.Delete(key)
	}
}

// ClearCache 清空缓存
func (s *AICacheService) ClearCache(cacheType string) int {
	s.mu.RLock()
	cache, exists := s.caches[cacheType]
	s.mu.RUnlock()

	if !exists {
		return 0
	}

	return cache.Clear()
}

// ClearAll 清空所有缓存
func (s *AICacheService) ClearAll() map[string]int {
	s.mu.RLock()
	defer s.mu.RUnlock()

	results := make(map[string]int)
	for cacheType, cache := range s.caches {
		results[cacheType] = cache.Clear()
	}

	log.Printf("已清空所有缓存: %v", results)
	return results
}

// GetStats 获取缓存统计
func (s *AICacheService) GetStats() map[string]interface{} {
	s.stats.mu.RLock()
	defer s.stats.mu.RUnlock()

	totalAccess := s.stats.hits + s.stats.misses
	if totalAccess > 0 {
		s.stats.hitRate = float64(s.stats.hits) / float64(totalAccess)
	}

	stats := map[string]interface{}{
		"totalCaches": s.stats.totalCaches,
		"totalItems":  s.stats.totalItems,
		"totalSize":   s.stats.totalSize,
		"hits":        s.stats.hits,
		"misses":      s.stats.misses,
		"evictions":   s.stats.evictions,
		"hitRate":     fmt.Sprintf("%.2f%%", s.stats.hitRate*100),
	}

	// 添加每个缓存的详细统计
	cacheStats := make(map[string]interface{})
	s.mu.RLock()
	for cacheType, cache := range s.caches {
		cacheStats[cacheType] = cache.GetStats()
	}
	s.mu.RUnlock()

	stats["caches"] = cacheStats
	return stats
}

// Preload 预加载缓存
func (s *AICacheService) Preload(cacheType string, items map[string]*ai.AnalysisResult) int {
	s.mu.RLock()
	cache, exists := s.caches[cacheType]
	s.mu.RUnlock()

	if !exists {
		return 0
	}

	count := 0
	for key, value := range items {
		if err := cache.Set(key, value); err == nil {
			count++
		}
	}

	log.Printf("预加载缓存 %s: %d/%d 项", cacheType, count, len(items))
	return count
}

// startCleanupScheduler 启动清理调度器
func (s *AICacheService) startCleanupScheduler() {
	s.cleanup.ticker = time.NewTicker(time.Minute)

	go func() {
		for {
			select {
			case <-s.cleanup.ticker.C:
				s.performCleanup()
			case <-s.cleanup.stopChan:
				s.cleanup.ticker.Stop()
				return
			}
		}
	}()

	log.Println("AI缓存清理调度器已启动")
}

// performCleanup 执行缓存清理
func (s *AICacheService) performCleanup() {
	s.mu.RLock()
	defer s.mu.RUnlock()

	now := time.Now()
	totalEvicted := 0

	for cacheType, cache := range s.caches {
		evicted := cache.cleanupExpired(now)
		totalEvicted += evicted

		if evicted > 0 {
			log.Printf("缓存 %s: 清理了 %d 个过期项", cacheType, evicted)
		}
	}

	if totalEvicted > 0 {
		s.stats.mu.Lock()
		s.stats.evictions += int64(totalEvicted)
		s.stats.mu.Unlock()
	}
}

// Stop 停止缓存服务
func (s *AICacheService) Stop() {
	s.cleanup.mu.Lock()
	defer s.cleanup.mu.Unlock()

	if s.cleanup.stopChan != nil {
		close(s.cleanup.stopChan)
		s.cleanup.stopChan = nil
	}

	log.Println("AI缓存服务已停止")
}

// AnalysisCache 方法

// Get 获取缓存项
func (c *AnalysisCache) Get(key string) (*ai.AnalysisResult, bool) {
	c.mu.RLock()
	item, exists := c.items[key]
	c.mu.RUnlock()

	if !exists {
		c.misses++
		return nil, false
	}

	// 检查是否过期
	if time.Since(item.createdAt) > c.ttl {
		c.mu.Lock()
		delete(c.items, key)
		c.evictions++
		c.mu.Unlock()
		c.misses++
		return nil, false
	}

	// 更新访问时间和命中计数
	c.mu.Lock()
	item.accessedAt = time.Now()
	item.hits++
	item.priority = c.calculatePriority(item)
	c.mu.Unlock()

	c.hits++
	return item.value, true
}

// Set 设置缓存项
func (c *AnalysisCache) Set(key string, value *ai.AnalysisResult) error {
	now := time.Now()

	// 估算大小
	size := c.estimateSize(value)

	item := &CacheItem{
		key:        key,
		value:      value,
		size:       size,
		createdAt:  now,
		accessedAt: now,
		hits:       0,
		priority:   0,
	}

	item.priority = c.calculatePriority(item)

	c.mu.Lock()
	defer c.mu.Unlock()

	// 如果缓存已满，执行淘汰
	if len(c.items) >= c.maxSize && c.items[key] == nil {
		c.evictOne()
	}

	// 存储项
	c.items[key] = item

	return nil
}

// Delete 删除缓存项
func (c *AnalysisCache) Delete(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if _, exists := c.items[key]; exists {
		delete(c.items, key)
	}
}

// Clear 清空缓存
func (c *AnalysisCache) Clear() int {
	c.mu.Lock()
	defer c.mu.Unlock()

	count := len(c.items)
	c.items = make(map[string]*CacheItem)
	c.hits = 0
	c.misses = 0
	c.evictions = 0

	return count
}

// GetStats 获取缓存统计
func (c *AnalysisCache) GetStats() map[string]interface{} {
	c.mu.RLock()
	defer c.mu.RUnlock()

	totalAccess := c.hits + c.misses
	hitRate := 0.0
	if totalAccess > 0 {
		hitRate = float64(c.hits) / float64(totalAccess)
	}

	return map[string]interface{}{
		"size":        len(c.items),
		"maxSize":     c.maxSize,
		"ttl":         c.ttl.String(),
		"hits":        c.hits,
		"misses":      c.misses,
		"evictions":   c.evictions,
		"hitRate":     fmt.Sprintf("%.2f%%", hitRate*100),
		"utilization": fmt.Sprintf("%.1f%%", float64(len(c.items))/float64(c.maxSize)*100),
	}
}

// cleanupExpired 清理过期项
func (c *AnalysisCache) cleanupExpired(now time.Time) int {
	c.mu.Lock()
	defer c.mu.Unlock()

	expired := make([]string, 0)
	for key, item := range c.items {
		if now.Sub(item.createdAt) > c.ttl {
			expired = append(expired, key)
		}
	}

	for _, key := range expired {
		delete(c.items, key)
		c.evictions++
	}

	return len(expired)
}

// evictOne 淘汰一个项
func (c *AnalysisCache) evictOne() {
	if len(c.items) == 0 {
		return
	}

	var evictKey string
	var lowestPriority float64 = 1e9

	now := time.Now()

	// 根据淘汰策略选择项
	for key, item := range c.items {
		priority := c.calculatePriority(item)

		// 考虑过期时间因素
		ageFactor := float64(now.Sub(item.createdAt)) / float64(c.ttl)
		adjustedPriority := priority * (1.0 + ageFactor*0.5)

		if adjustedPriority < lowestPriority {
			lowestPriority = adjustedPriority
			evictKey = key
		}
	}

	if evictKey != "" {
		delete(c.items, evictKey)
		c.evictions++
	}
}

// calculatePriority 计算优先级
func (c *AnalysisCache) calculatePriority(item *CacheItem) float64 {
	// 基础优先级计算
	// 考虑因素：命中次数、最近访问时间、创建时间

	now := time.Now()
	_ = now.Sub(item.createdAt)

	// 命中率权重
	hitWeight := 1.0 / float64(item.hits+1)

	// 时间衰减因子（最近访问的项优先级高）
	timeDecay := float64(now.Sub(item.accessedAt)) / float64(time.Hour)

	// 综合优先级（值越小优先级越低，越可能被淘汰）
	return hitWeight * (1.0 + timeDecay*0.1)
}

// estimateSize 估算分析结果大小
func (c *AnalysisCache) estimateSize(result *ai.AnalysisResult) int {
	// 简单估算：基于JSON序列化长度
	if result == nil {
		return 0
	}

	data, err := json.Marshal(result)
	if err != nil {
		return 1024 // 默认1KB
	}

	return len(data)
}

// CacheStatistics 方法

// recordHit 记录命中
func (cs *CacheStatistics) recordHit() {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	cs.hits++
}

// recordMiss 记录未命中
func (cs *CacheStatistics) recordMiss() {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	cs.misses++
}

// recordEviction 记录淘汰
func (cs *CacheStatistics) recordEviction(count int) {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	cs.evictions += int64(count)
}

// updateSize 更新大小统计
func (cs *CacheStatistics) updateSize(delta int) {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	cs.totalSize += int64(delta)
}

// updateItemCount 更新项数统计
func (cs *CacheStatistics) updateItemCount(delta int) {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	cs.totalItems += delta
}
