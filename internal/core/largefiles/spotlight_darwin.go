//go:build darwin

package largefiles

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"time"

	"github.com/HanoCode/CachePal/internal/core/identity"
)

// ScanSpotlight 用 macOS Spotlight（mdfind）快速收集 ≥ 硬下限的文件，
// 再用 os.Lstat 复核大小与修改时间。相比完整遍历更快，但只能看到已索引的文件。
// 结果仍写入会话的 retained，Filter 换阈值时不重扫（与完整扫描一致）。
func (s *Scanner) ScanSpotlight(ctx context.Context, roots []string, minBytes int64, excl Exclusions, protected ProtectedCheck, onProgress func(Progress)) (Result, error) {
	floor := minBytes
	if floor < CandidateFloorBytes {
		floor = CandidateFloorBytes
	}
	s.mu.Lock()
	s.retained = nil
	s.skipped = 0
	s.seenFiles = make(map[identity.FileIdentity]bool)
	// 记录初始阈值；候选一律保留下限层，改阈值时不重扫。
	s.initialMinBytes = minBytes
	s.candidateFloor = CandidateFloorBytes
	scanCtx, cancel := context.WithCancel(ctx)
	s.spotlightCancel = cancel
	s.mu.Unlock()
	defer func() {
		cancel()
		s.mu.Lock()
		s.spotlightCancel = nil
		s.mu.Unlock()
	}()

	minBytes = floor
	start := time.Now()
	var scannedItems, scannedBytes, foundItems, foundBytes atomic.Int64
	lastEmit := atomic.Int64{}
	emit := progressEmitter(start, &lastEmit, onProgress, &scannedItems, &scannedBytes, &foundItems, &foundBytes)

	cleanRoots := normalizeRoots(roots)
	seen := map[string]bool{}
	for _, root := range cleanRoots {
		if scanCtx.Err() != nil || s.canceled.Load() {
			break
		}
		info, err := os.Lstat(root)
		if err != nil {
			s.addSkipped()
			continue
		}
		if !info.IsDir() {
			// 单文件根不走 mdfind（-onlyin 只接受目录），直接按同一规则判定。
			if !seen[root] {
				seen[root] = true
				if addSpotlightFile(s, root, info, cleanRoots, excl, protected, &scannedItems, &scannedBytes, &foundItems, &foundBytes) {
					emit(root)
				}
			}
			continue
		}
		if err := s.spotlightRoot(scanCtx, root, cleanRoots, excl, protected, emit, seen, &scannedItems, &scannedBytes, &foundItems, &foundBytes); err != nil {
			if scanCtx.Err() != nil || s.canceled.Load() {
				break
			}
			return s.finish(cleanRoots, minBytes, fmt.Errorf("快速扫描失败：%w", err))
		}
	}

	return s.finish(cleanRoots, minBytes, scanCtx.Err())
}

// spotlightRoot 查询单个根目录，逐条复核后收入候选；seen 跨根去重。
func (s *Scanner) spotlightRoot(ctx context.Context, root string, roots []string, excl Exclusions, protected ProtectedCheck, emit func(string), seen map[string]bool, scannedItems, scannedBytes, foundItems, foundBytes *atomic.Int64) error {
	query := fmt.Sprintf("kMDItemFSSize >= %d", CandidateFloorBytes)
	cmd := exec.CommandContext(ctx, "mdfind", "-onlyin", root, query)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	lines := bufio.NewScanner(out)
	lines.Buffer(make([]byte, 64*1024), 1024*1024)
	for lines.Scan() {
		if ctx.Err() != nil || s.canceled.Load() {
			break
		}
		p := strings.TrimSpace(lines.Text())
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		emit(p)
		info, err := os.Lstat(p)
		if err != nil {
			s.addSkipped()
			continue
		}
		if addSpotlightFile(s, p, info, roots, excl, protected, scannedItems, scannedBytes, foundItems, foundBytes) {
			continue
		}
	}
	if err := cmd.Wait(); err != nil && ctx.Err() == nil && !s.canceled.Load() {
		return err
	}
	return lines.Err()
}

// addSpotlightFile 对 mdfind 结果做与完整遍历同款的排除/保护/下限判定；
// 返回是否真的收入候选（供进度计数与去重使用）。
func addSpotlightFile(s *Scanner, p string, info os.FileInfo, roots []string, excl Exclusions, protected ProtectedCheck, scannedItems, scannedBytes, foundItems, foundBytes *atomic.Int64) bool {
	if !info.Mode().IsRegular() || info.Size() < CandidateFloorBytes {
		return false
	}
	underRoot := false
	for _, root := range roots {
		if isUnder(p, root) {
			underRoot = true
			break
		}
	}
	if !underRoot || pathExcluded(p, excl) {
		s.addSkipped()
		return false
	}
	if protected != nil {
		if err := protected(p); err != nil {
			s.addSkipped()
			return false
		}
	}
	scannedItems.Add(1)
	scannedBytes.Add(info.Size())
	s.consider(p, info, nil, foundItems, foundBytes)
	return true
}
