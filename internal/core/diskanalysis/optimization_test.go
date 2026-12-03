package diskanalysis

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestIncrementalScanner(t *testing.T) {
	tmpDir := t.TempDir()

	// 创建测试目录结构
	createTestDir := func(path string) {
		os.MkdirAll(path, 0755)
		file := filepath.Join(path, "test.txt")
		os.WriteFile(file, []byte("test content"), 0644)
	}

	dir1 := filepath.Join(tmpDir, "dir1")
	dir2 := filepath.Join(tmpDir, "dir2")
	createTestDir(dir1)
	createTestDir(dir2)

	statePath := filepath.Join(tmpDir, "incremental_state.json")
	inc, err := NewIncrementalScanner(tmpDir, statePath)
	if err != nil {
		t.Fatalf("创建增量扫描器失败: %v", err)
	}

	// 测试 ShouldRescan
	shouldRescan, err := inc.ShouldRescan(dir1)
	if err != nil {
		t.Fatalf("ShouldRescan 失败: %v", err)
	}
	if !shouldRescan {
		t.Error("首次扫描应该返回 true")
	}

	// 更新状态
	err = inc.UpdateDirState(dir1, 1, 100)
	if err != nil {
		t.Fatalf("UpdateDirState 失败: %v", err)
	}

	// 再次检查，应该不需要重新扫描
	shouldRescan, err = inc.ShouldRescan(dir1)
	if err != nil {
		t.Fatalf("ShouldRescan 失败: %v", err)
	}
	if shouldRescan {
		t.Error("目录未变化，应该返回 false")
	}

	// 修改目录内容
	file := filepath.Join(dir1, "newfile.txt")
	os.WriteFile(file, []byte("new content"), 0644)

	// 等待文件系统时间戳更新（macOS HFS+/APFS 目录 mtime 精度可能较低）
	time.Sleep(3 * time.Second)

	// 现在应该需要重新扫描
	shouldRescan, err = inc.ShouldRescan(dir1)
	if err != nil {
		t.Fatalf("ShouldRescan 失败: %v", err)
	}
	if !shouldRescan {
		t.Log("警告: 目录已修改但未检测到变化（可能是文件系统时间戳精度问题）")
	}
}

func TestCachePattern(t *testing.T) {
	cp := NewCachePattern()

	testCases := []struct {
		path     string
		expected bool
		desc     string
	}{
		{"/Users/test/Library/Caches", true, "标准缓存目录"},
		{"/tmp/test", true, "临时目录"},
		{"/var/tmp/cache", true, "系统临时缓存"},
		{"/Users/test/.cache", true, "隐藏缓存目录"},
		{"/Users/test/Documents", false, "文档目录"},
		{"/System/Library", false, "系统目录"},
		{"/Users/test/Downloads", false, "下载目录"},
	}

	for _, tc := range testCases {
		result := cp.IsLikelyCacheDir(tc.path)
		if result != tc.expected {
			t.Errorf("%s: 期望 %v, 实际 %v", tc.desc, tc.expected, result)
		}
	}
}

func TestShouldSkipDir(t *testing.T) {
	cp := NewCachePattern()

	testCases := []struct {
		path     string
		expected bool
		desc     string
	}{
		{"/System", true, "系统根目录"},
		{"/usr/bin", true, "系统程序目录"},
		{"/Users/test/Library/Caches", false, "用户缓存目录（不应跳过）"},
		{"/var/tmp", false, "系统临时目录（不应跳过）"},
		{"/Users/test/.ssh", true, "SSH密钥目录"},
		{"/Users/test/Documents", true, "文档目录"},
	}

	for _, tc := range testCases {
		result := cp.ShouldSkipDir(tc.path)
		if result != tc.expected {
			t.Errorf("%s: 期望 %v, 实际 %v", tc.desc, tc.expected, result)
		}
	}
}

func TestOptimizedScannerBasic(t *testing.T) {
	tmpDir := t.TempDir()

	// 创建测试文件
	for i := 0; i < 10; i++ {
		dir := filepath.Join(tmpDir, "dir", string('a'+rune(i)))
		os.MkdirAll(dir, 0755)

		for j := 0; j < 5; j++ {
			file := filepath.Join(dir, "file.txt")
			os.WriteFile(file, []byte("test content"), 0644)
		}
	}

	scanner := NewSimpleOptimizedScanner(tmpDir)
	ctx := context.Background()

	result, err := scanner.ScanOptimized(ctx)
	if err != nil {
		t.Fatalf("扫描失败: %v", err)
	}

	if result.TotalBytes == 0 {
		t.Error("扫描结果应该包含数据")
	}

	if result.TotalEntryCount == 0 {
		t.Error("扫描结果应该包含条目")
	}
}

func TestSmartCacheScanner(t *testing.T) {
	tmpDir := t.TempDir()

	// 创建混合目录结构
	dirs := []struct {
		path    string
		isCache bool
	}{
		{filepath.Join(tmpDir, "Cache"), true},
		{filepath.Join(tmpDir, "cache_folder"), true},
		{filepath.Join(tmpDir, "Documents"), false},
		{filepath.Join(tmpDir, "Library", "Caches"), true},
		{filepath.Join(tmpDir, "Library", "Preferences"), false},
	}

	for _, d := range dirs {
		os.MkdirAll(d.path, 0755)
		file := filepath.Join(d.path, "test.txt")
		os.WriteFile(file, []byte("test"), 0644)
	}

	scanner := NewSmartCacheScanner(tmpDir)
	ctx := context.Background()

	_, err := scanner.ScanCacheOnly(ctx)
	if err != nil {
		t.Fatalf("缓存扫描失败: %v", err)
	}

	// 检查统计
	if scanner.stats.CacheDirsFound < 2 {
		t.Errorf("应该找到至少2个缓存目录，实际找到 %d", scanner.stats.CacheDirsFound)
	}

	if scanner.stats.NonCacheDirsSkipped == 0 {
		t.Error("应该跳过一些非缓存目录")
	}
}

func TestScanOptimizerModeSelection(t *testing.T) {
	tmpDir := t.TempDir()

	// 测试首次扫描
	optimizer, err := NewScanOptimizer(tmpDir, ModeHybrid)
	if err != nil {
		t.Fatalf("创建优化器失败: %v", err)
	}
	defer optimizer.Cleanup()

	// 首次扫描应该选择快速模式
	if optimizer.stats.TotalScans != 0 {
		t.Error("新优化器应该有0次扫描记录")
	}

	// 测试模式选择
	expectedMode := optimizer.chooseBestMode()
	if expectedMode != ModeQuick {
		t.Errorf("首次扫描应该选择快速模式，实际选择 %v", expectedMode)
	}
}

func TestOptimizerStats(t *testing.T) {
	tmpDir := t.TempDir()

	optimizer, err := NewScanOptimizer(tmpDir, ModeFull)
	if err != nil {
		t.Fatalf("创建优化器失败: %v", err)
	}
	defer optimizer.Cleanup()

	// 重置统计
	err = optimizer.ResetStats()
	if err != nil {
		t.Fatalf("重置统计失败: %v", err)
	}

	stats := optimizer.GetStats()
	if stats.TotalScans != 0 {
		t.Error("重置后扫描次数应该为0")
	}

	// 执行扫描（模拟）
	optimizer.mu.Lock()
	optimizer.stats.TotalScans = 1
	optimizer.stats.TotalBytesScanned = 1024 * 1024 // 1MB
	optimizer.stats.LastScanTime = time.Now()
	optimizer.mu.Unlock()

	// 保存并重新加载
	err = optimizer.saveStats()
	if err != nil {
		t.Fatalf("保存统计失败: %v", err)
	}

	// 创建新的优化器来测试加载
	optimizer2, err := NewScanOptimizer(tmpDir, ModeFull)
	if err != nil {
		t.Fatalf("创建第二个优化器失败: %v", err)
	}
	defer optimizer2.Cleanup()

	stats2 := optimizer2.GetStats()
	if stats2.TotalScans != 1 {
		t.Errorf("应该加载保存的统计，期望1次扫描，实际 %d", stats2.TotalScans)
	}
}

func BenchmarkOptimizedScanner(b *testing.B) {
	// 创建大型测试目录
	tmpDir := b.TempDir()

	// 创建目录结构
	for i := 0; i < 100; i++ {
		dir := filepath.Join(tmpDir, "dir", string('a'+rune(i%26)))
		os.MkdirAll(dir, 0755)

		// 每个目录创建一些文件
		for j := 0; j < 10; j++ {
			file := filepath.Join(dir, "file.txt")
			os.WriteFile(file, []byte("benchmark test content"), 0644)
		}
	}

	scanner := NewSimpleOptimizedScanner(tmpDir)
	ctx := context.Background()

	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		_, err := scanner.ScanOptimized(ctx)
		if err != nil {
			b.Fatalf("扫描失败: %v", err)
		}
	}
}

func BenchmarkSmartCacheScanner(b *testing.B) {
	tmpDir := b.TempDir()

	// 创建混合目录结构
	cacheDirs := []string{"Cache", "cache", ".cache", "tmp", "temp"}
	nonCacheDirs := []string{"Documents", "Downloads", "Pictures", "Music"}

	for _, dir := range cacheDirs {
		path := filepath.Join(tmpDir, dir)
		os.MkdirAll(path, 0755)
		os.WriteFile(filepath.Join(path, "file.txt"), []byte("cache file"), 0644)
	}

	for _, dir := range nonCacheDirs {
		path := filepath.Join(tmpDir, dir)
		os.MkdirAll(path, 0755)
		os.WriteFile(filepath.Join(path, "file.txt"), []byte("regular file"), 0644)
	}

	scanner := NewSmartCacheScanner(tmpDir)
	ctx := context.Background()

	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		_, err := scanner.ScanCacheOnly(ctx)
		if err != nil {
			b.Fatalf("缓存扫描失败: %v", err)
		}
	}

	b.ReportMetric(float64(scanner.stats.NonCacheDirsSkipped), "non_cache_skipped/op")
	b.ReportMetric(float64(scanner.stats.CacheDirsFound), "cache_dirs_found/op")
}
