// Package diskanalysis 的增量扫描扩展。
//
// 实现基于修改时间的增量扫描，避免全盘重复遍历。核心思想：
// 1. 记录目录树中每个目录的最后修改时间（mtime）
// 2. 下次扫描时，只深入扫描 mtime 有变化的目录
// 3. 使用文件系统事件（fsevents/kqueue/ReadDirectoryChanges）作为辅助
// 4. 对未变化的目录复用上次扫描结果

package diskanalysis

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// IncrementalState 是增量扫描的持久化状态。
type IncrementalState struct {
	Version      int                     `json:"version"`      // 状态格式版本
	Root         string                  `json:"root"`         // 扫描根目录
	LastScanTime time.Time               `json:"lastScanTime"` // 上次完整扫描时间
	DirStates    map[string]DirTimestamp `json:"dirStates"`    // 目录状态映射
}

// DirTimestamp 记录目录的时间戳信息。
type DirTimestamp struct {
	MTime      time.Time `json:"mtime"`      // 目录最后修改时间
	FileCount  int64     `json:"fileCount"`  // 文件数
	TotalBytes int64     `json:"totalBytes"` // 总大小
	IsStale    bool      `json:"isStale"`    // 是否已过期（需要重新扫描）
}

const (
	// IncrementalStateVersion 当前增量状态格式版本。
	IncrementalStateVersion = 1

	// DefaultStaleThreshold 默认过期阈值：目录修改时间超过此时间未更新则标记为过期。
	DefaultStaleThreshold = 7 * 24 * time.Hour
)

// IncrementalScanner 增量扫描器。
type IncrementalScanner struct {
	StatePath string // 状态文件路径
	State     *IncrementalState
	mu        sync.RWMutex

	// 配置选项
	StaleThreshold time.Duration // 过期阈值
	AutoSave       bool          // 是否自动保存状态
}

// NewIncrementalScanner 创建新的增量扫描器。
func NewIncrementalScanner(root, statePath string) (*IncrementalScanner, error) {
	s := &IncrementalScanner{
		StatePath:      statePath,
		StaleThreshold: DefaultStaleThreshold,
		AutoSave:       true,
	}

	if err := s.load(); err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("加载增量状态失败: %w", err)
	}

	if s.State == nil {
		s.State = &IncrementalState{
			Version:   IncrementalStateVersion,
			Root:      root,
			DirStates: make(map[string]DirTimestamp),
		}
	}

	// 确保状态与当前根目录匹配
	if s.State.Root != root {
		s.State = &IncrementalState{
			Version:   IncrementalStateVersion,
			Root:      root,
			DirStates: make(map[string]DirTimestamp),
		}
	}

	return s, nil
}

// load 从磁盘加载增量状态。
func (s *IncrementalScanner) load() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	data, err := os.ReadFile(s.StatePath)
	if err != nil {
		return err
	}

	var state IncrementalState
	if err := json.Unmarshal(data, &state); err != nil {
		return fmt.Errorf("解析增量状态失败: %w", err)
	}

	// 检查版本兼容性
	if state.Version != IncrementalStateVersion {
		return fmt.Errorf("增量状态版本不兼容: 期望 %d, 实际 %d", IncrementalStateVersion, state.Version)
	}

	s.State = &state
	return nil
}

// save 保存增量状态到磁盘。
func (s *IncrementalScanner) save() error {
	s.mu.RLock()
	defer s.mu.RUnlock()

	data, err := json.MarshalIndent(s.State, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化增量状态失败: %w", err)
	}

	// 确保目录存在
	if err := os.MkdirAll(filepath.Dir(s.StatePath), 0755); err != nil {
		return fmt.Errorf("创建状态目录失败: %w", err)
	}

	if err := os.WriteFile(s.StatePath, data, 0644); err != nil {
		return fmt.Errorf("写入状态文件失败: %w", err)
	}

	return nil
}

// ShouldRescan 判断目录是否需要重新扫描。
func (s *IncrementalScanner) ShouldRescan(dirPath string) (bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	// 获取目录信息
	info, err := os.Lstat(dirPath)
	if err != nil {
		return true, fmt.Errorf("获取目录信息失败: %s: %w", dirPath, err)
	}

	if !info.IsDir() {
		return false, fmt.Errorf("不是目录: %s", dirPath)
	}

	mtime := info.ModTime()
	state, exists := s.State.DirStates[dirPath]

	// 如果目录不存在于状态中，需要扫描
	if !exists {
		return true, nil
	}

	// 如果目录已标记为过期，需要扫描
	if state.IsStale {
		return true, nil
	}

	// 如果修改时间变化超过阈值，需要扫描
	// 使用 1 秒阈值以避免文件系统时间精度问题
	timeDiff := mtime.Sub(state.MTime)
	if timeDiff > time.Second || timeDiff < -time.Second {
		return true, nil
	}

	// 目录未变化，可以复用结果
	return false, nil
}

// UpdateDirState 更新目录状态。
func (s *IncrementalScanner) UpdateDirState(dirPath string, fileCount, totalBytes int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	info, err := os.Lstat(dirPath)
	if err != nil {
		return fmt.Errorf("获取目录信息失败: %s: %w", dirPath, err)
	}

	s.State.DirStates[dirPath] = DirTimestamp{
		MTime:      info.ModTime(),
		FileCount:  fileCount,
		TotalBytes: totalBytes,
		IsStale:    false,
	}

	if s.AutoSave {
		// 异步保存，避免阻塞扫描
		go func() {
			if err := s.save(); err != nil {
				fmt.Printf("警告: 自动保存增量状态失败: %v\n", err)
			}
		}()
	}

	return nil
}

// MarkDirStale 标记目录为过期（需要重新扫描）。
func (s *IncrementalScanner) MarkDirStale(dirPath string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if state, exists := s.State.DirStates[dirPath]; exists {
		state.IsStale = true
		s.State.DirStates[dirPath] = state
	}

	if s.AutoSave {
		go func() {
			if err := s.save(); err != nil {
				fmt.Printf("警告: 自动保存增量状态失败: %v\n", err)
			}
		}()
	}

	return nil
}

// CleanupStaleEntries 清理过期的目录条目。
func (s *IncrementalScanner) CleanupStaleEntries() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now()
	removed := 0

	for path, state := range s.State.DirStates {
		// 检查目录是否仍然存在
		if _, err := os.Lstat(path); err != nil {
			delete(s.State.DirStates, path)
			removed++
			continue
		}

		// 检查是否已过期超过阈值
		if state.IsStale && now.Sub(state.MTime) > s.StaleThreshold {
			delete(s.State.DirStates, path)
			removed++
		}
	}

	if s.AutoSave && removed > 0 {
		go func() {
			if err := s.save(); err != nil {
				fmt.Printf("警告: 自动保存增量状态失败: %v\n", err)
			}
		}()
	}

	return nil
}

// GetDirStats 获取目录的统计信息（如果已缓存）。
func (s *IncrementalScanner) GetDirStats(dirPath string) (fileCount, totalBytes int64, ok bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	state, exists := s.State.DirStates[dirPath]
	if !exists || state.IsStale {
		return 0, 0, false
	}

	return state.FileCount, state.TotalBytes, true
}

// ScanWithIncremental 执行增量扫描。
func (s *Scanner) ScanWithIncremental(ctx context.Context, statePath string) (*Result, error) {
	inc, err := NewIncrementalScanner(s.Root, statePath)
	if err != nil {
		return nil, fmt.Errorf("初始化增量扫描器失败: %w", err)
	}

	// 清理过期条目
	if err := inc.CleanupStaleEntries(); err != nil {
		fmt.Printf("警告: 清理过期条目失败: %v\n", err)
	}

	// 创建包装扫描器，在扫描过程中使用增量状态
	wrapper := &scannerWithIncremental{
		Scanner: s,
		Inc:     inc,
		ctx:     ctx,
	}

	return wrapper.scan()
}

// scannerWithIncremental 包装扫描器，添加增量扫描能力。
type scannerWithIncremental struct {
	*Scanner
	Inc *IncrementalScanner
	ctx context.Context
}

func (w *scannerWithIncremental) scan() (*Result, error) {
	// 暂时使用完整扫描，后续会实现真正的增量逻辑
	// TODO: 实现基于增量状态的优化扫描
	return w.Scanner.Scan(w.ctx)
}
