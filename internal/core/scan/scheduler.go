// Package scan 的智能调度器，统一管理所有扫描任务
package scan

import (
	"context"
	"fmt"
	"runtime"
	"sync"
	"time"
)

// ScanType 定义扫描类型
type ScanType string

const (
	ScanTypeDisk      ScanType = "disk"      // 磁盘空间分析
	ScanTypeDuplicate ScanType = "duplicate" // 重复文件
	ScanTypeLargeFile ScanType = "largefile" // 大文件
	ScanTypeProject   ScanType = "project"   // 项目缓存
)

// ScanPriority 定义扫描优先级
type ScanPriority int

const (
	PriorityInteractive ScanPriority = 100 // 用户交互，最高优先级
	PriorityBackground  ScanPriority = 50  // 后台任务，中等优先级
	PriorityIdle        ScanPriority = 10  // 空闲任务，最低优先级
)

// ScanJob 定义扫描任务
type ScanJob struct {
	ID        string
	Type      ScanType
	Priority  ScanPriority
	Roots     []string
	Params    map[string]interface{}
	Cancel    context.CancelFunc
	StartedAt time.Time
}

// SystemMetrics 系统指标
type SystemMetrics struct {
	Timestamp   time.Time
	CPULoad     float64 // 0-1
	MemoryUsage float64 // 0-1
	ActiveScans int
	TotalScans  int
}

// Scheduler 智能扫描调度器
type Scheduler struct {
	mu sync.RWMutex

	// 任务管理
	jobs     map[string]*ScanJob
	jobQueue []*ScanJob // 按优先级排序的队列

	// 资源管理
	maxConcurrent int
	activeJobs    int

	// 性能监控
	metricsHistory []SystemMetrics
	lastMetricTime time.Time

	// 配置
	config SchedulerConfig
}

// SchedulerConfig 调度器配置
type SchedulerConfig struct {
	MaxConcurrent   int           // 最大并发任务数
	MetricsInterval time.Duration // 指标收集间隔
	AdaptiveMode    bool          // 是否启用自适应模式
	LowCPULimit     float64       // 低CPU负载阈值
	HighCPULimit    float64       // 高CPU负载阈值
	LowMemoryLimit  float64       // 低内存阈值
}

// DefaultConfig 返回默认配置
func DefaultConfig() SchedulerConfig {
	return SchedulerConfig{
		MaxConcurrent:   max(1, runtime.NumCPU()/2), // 默认CPU核心数的一半
		MetricsInterval: 5 * time.Second,
		AdaptiveMode:    true,
		LowCPULimit:     0.3,
		HighCPULimit:    0.7,
		LowMemoryLimit:  0.8,
	}
}

// NewScheduler 创建新的调度器
func NewScheduler(config SchedulerConfig) *Scheduler {
	if config.MaxConcurrent <= 0 {
		config.MaxConcurrent = DefaultConfig().MaxConcurrent
	}

	return &Scheduler{
		jobs:           make(map[string]*ScanJob),
		jobQueue:       make([]*ScanJob, 0),
		maxConcurrent:  config.MaxConcurrent,
		config:         config,
		metricsHistory: make([]SystemMetrics, 0, 100),
	}
}

// Submit 提交扫描任务
func (s *Scheduler) Submit(ctx context.Context, jobType ScanType, priority ScanPriority, roots []string, params map[string]interface{}) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	jobID := generateJobID(jobType)
	ctx, cancel := context.WithCancel(ctx)

	job := &ScanJob{
		ID:        jobID,
		Type:      jobType,
		Priority:  priority,
		Roots:     roots,
		Params:    params,
		Cancel:    cancel,
		StartedAt: time.Now(),
	}

	s.jobs[jobID] = job
	s.insertJobToQueue(job)

	// 尝试立即执行
	go s.tryExecuteNext()

	return jobID, nil
}

// Cancel 取消任务
func (s *Scheduler) Cancel(jobID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	job, exists := s.jobs[jobID]
	if !exists {
		return false
	}

	if job.Cancel != nil {
		job.Cancel()
	}

	// 从队列中移除
	s.removeJobFromQueue(jobID)
	delete(s.jobs, jobID)

	if jobStarted(job) {
		s.activeJobs--
	}

	return true
}

// GetStatus 获取任务状态
func (s *Scheduler) GetStatus(jobID string) (map[string]interface{}, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	job, exists := s.jobs[jobID]
	if !exists {
		return nil, false
	}

	status := map[string]interface{}{
		"id":             job.ID,
		"type":           job.Type,
		"priority":       job.Priority,
		"started_at":     job.StartedAt,
		"age_seconds":    time.Since(job.StartedAt).Seconds(),
		"active":         jobStarted(job),
		"queue_position": s.getQueuePosition(jobID),
	}

	return status, true
}

// GetSystemMetrics 获取系统指标
func (s *Scheduler) GetSystemMetrics() SystemMetrics {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if len(s.metricsHistory) == 0 {
		return SystemMetrics{}
	}

	return s.metricsHistory[len(s.metricsHistory)-1]
}

// RecommendConfig 推荐扫描配置
func (s *Scheduler) RecommendConfig(jobType ScanType, roots []string) map[string]interface{} {
	metrics := s.GetSystemMetrics()
	recommendations := make(map[string]interface{})

	// 基于系统负载推荐
	if metrics.CPULoad > s.config.HighCPULimit {
		recommendations["warning"] = "系统CPU负载较高"
		recommendations["suggest_delay"] = true
		recommendations["suggest_reduce_concurrency"] = true
	}

	if metrics.MemoryUsage > s.config.LowMemoryLimit {
		recommendations["warning"] = "系统内存使用较高"
		recommendations["suggest_limit_memory"] = true
	}

	// 基于扫描类型推荐
	switch jobType {
	case ScanTypeDuplicate:
		// 重复文件扫描是CPU密集型的
		if metrics.CPULoad > 0.5 {
			recommendations["max_hash_workers"] = max(1, runtime.NumCPU()/4)
			recommendations["use_sampling_only"] = true
		} else {
			recommendations["max_hash_workers"] = max(2, runtime.NumCPU()/2)
		}

	case ScanTypeDisk:
		// 磁盘分析是IO密集型的
		recommendations["use_dirindex"] = true
		recommendations["max_depth"] = 6
		if len(roots) > 1 {
			recommendations["suggest_sequential"] = true
		}

	case ScanTypeLargeFile:
		// 大文件扫描可以混合策略
		recommendations["candidate_threshold"] = int64(100 * 1024 * 1024) // 100MB
		if metrics.CPULoad < 0.3 {
			recommendations["suggest_full_scan"] = true
		} else {
			recommendations["suggest_quick_scan"] = true
		}

	case ScanTypeProject:
		// 项目扫描通常较轻量
		recommendations["max_depth"] = 3
		recommendations["skip_git_check"] = metrics.CPULoad > 0.6
	}

	return recommendations
}

// 辅助函数
func (s *Scheduler) tryExecuteNext() {
	s.mu.Lock()
	defer s.mu.Unlock()

	// 检查是否可以执行新任务
	if s.activeJobs >= s.maxConcurrent || len(s.jobQueue) == 0 {
		return
	}

	// 查找最高优先级的待执行任务
	for i, job := range s.jobQueue {
		if !jobStarted(job) {
			// 标记为活跃
			s.activeJobs++
			// 从队列中移除（将在任务完成后彻底删除）
			s.jobQueue = append(s.jobQueue[:i], s.jobQueue[i+1:]...)

			// 在goroutine中执行
			go s.executeJob(job)
			break
		}
	}
}

func (s *Scheduler) executeJob(job *ScanJob) {
	// 这里实际执行扫描任务
	// 根据job.Type调用相应的扫描器

	defer func() {
		s.mu.Lock()
		s.activeJobs--
		delete(s.jobs, job.ID)
		s.mu.Unlock()

		// 尝试执行下一个任务
		go s.tryExecuteNext()
	}()

	// 模拟任务执行
	time.Sleep(100 * time.Millisecond)
}

func (s *Scheduler) insertJobToQueue(job *ScanJob) {
	// 按优先级插入队列
	for i, existing := range s.jobQueue {
		if job.Priority > existing.Priority {
			s.jobQueue = append(s.jobQueue[:i], append([]*ScanJob{job}, s.jobQueue[i:]...)...)
			return
		}
	}
	s.jobQueue = append(s.jobQueue, job)
}

func (s *Scheduler) removeJobFromQueue(jobID string) {
	for i, job := range s.jobQueue {
		if job.ID == jobID {
			s.jobQueue = append(s.jobQueue[:i], s.jobQueue[i+1:]...)
			return
		}
	}
}

func (s *Scheduler) getQueuePosition(jobID string) int {
	for i, job := range s.jobQueue {
		if job.ID == jobID {
			return i
		}
	}
	return -1
}

func jobStarted(job *ScanJob) bool {
	// 简单的判断：如果任务有cancel函数且开始时间不是零值，则认为已开始
	return job.Cancel != nil && !job.StartedAt.IsZero()
}

func generateJobID(jobType ScanType) string {
	return fmt.Sprintf("%s-%d-%d", jobType, time.Now().Unix(), fastRand())
}

// 简单的快速随机数生成
var randSeed uint32 = uint32(time.Now().UnixNano())

func fastRand() uint32 {
	randSeed = randSeed*1664525 + 1013904223
	return randSeed
}
