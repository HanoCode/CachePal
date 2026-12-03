package largefiles

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// 本文件建立大文件扫描的性能基线。夹具用 Truncate 生成稀疏文件：只占目录项
// 不占磁盘块，基准可以在 CI 上稳定运行，不需要真实写入几十 GB 数据。
//
// 夹具在 TestMain 里一次性建立并清理，基准计时只包含扫描本身。这一点很关键：
// 若把建树/删树算进 b.N 循环，Unlinkat 会占到 profile 的三分之一，测到的是
// 夹具成本而不是扫描成本。
//
// 已测结论（Apple M1 Pro / APFS，go test -bench=. -benchtime=5x）：
//
//	BenchmarkScan               ~680-870 ms/op   4 万条目（1.1 万目录 + 2 万文件 + 子目录）
//	BenchmarkFilter             ~50-80 µs/op     2000 个候选的内存重过滤
//	BenchmarkScanWithExclusions ~680 ms/op       配置了名称/前缀/保护判定
//
// 对照实验（同一次运行内）：
//   - 裸 filepath.WalkDir（不做任何处理）：900ms ~ 1.2s，与本包完整扫描同量级；
//   - WalkDir + 仅对文件 d.Info()：约 900ms。
//
// 结论：完整扫描的时间几乎全部由 lstat/readdir 系统调用构成，用户态逻辑
// （排除判定、进度、候选收集）已不是瓶颈。因此提高全盘吞吐的方向是减少遍历
// 本身（跳过已知无关目录、利用 Spotlight 索引），而不是继续压缩回调逻辑。
// 这也说明「快速扫描（mdfind）」在 150 万条目的全盘场景收益巨大。
//
// Filter 比整树扫描快 4 个数量级：「改阈值不重扫」的内存重过滤策略成立。

var (
	fixtureOnce sync.Once
	fixtureRoot string
	fixtureDir  string
)

// buildTree 生成一棵 width^depth 的目录树，文件均匀分布在叶子目录，返回根路径。
// indexed 个文件为 indexedSize，其余为 smallSize；因此落盘内容为 0 字节。
func buildTree(tb testing.TB, root string, width, depth, files int, indexed int, indexedSize, smallSize int64) string {
	tb.Helper()

	var leaves []string
	var walk func(dir string, level int)
	walk = func(dir string, level int) {
		if level == depth {
			leaves = append(leaves, dir)
			return
		}
		for i := 0; i < width; i++ {
			sub := filepath.Join(dir, fmt.Sprintf("d%02d", i))
			if err := os.MkdirAll(sub, 0o755); err != nil {
				tb.Fatal(err)
			}
			walk(sub, level+1)
		}
	}
	walk(root, 0)

	for i := 0; i < files; i++ {
		dir := leaves[i%len(leaves)]
		if sub := i / len(leaves); sub > 0 {
			dir = filepath.Join(dir, fmt.Sprintf("s%04d", sub))
			if err := os.MkdirAll(dir, 0o755); err != nil {
				tb.Fatal(err)
			}
		}
		size := smallSize
		if i < indexed {
			size = indexedSize
		}
		f, err := os.Create(filepath.Join(dir, fmt.Sprintf("f%05d.bin", i)))
		if err != nil {
			tb.Fatal(err)
		}
		if size > 0 {
			if err := f.Truncate(size); err != nil {
				f.Close()
				tb.Fatal(err)
			}
		}
		if err := f.Close(); err != nil {
			tb.Fatal(err)
		}
	}
	return root
}

// sharedTree 返回跨基准共享的夹具树（只建一次）。
// 1 万目录 + 2 万文件，其中 2000 个文件达到候选下限。
func sharedTree(b *testing.B) string {
	b.Helper()
	fixtureOnce.Do(func() {
		dir, err := os.MkdirTemp("", "cachepal-largefiles-bench-")
		if err != nil {
			b.Fatal(err)
		}
		fixtureDir = dir
		fixtureRoot = buildTree(b, dir, 3, 3, 20000, 2000, CandidateFloorBytes+(1<<20), 8<<10)
	})
	if fixtureRoot == "" {
		b.Skip("fixture build failed")
	}
	return fixtureRoot
}

// TestMain 在所有测试/基准结束后统一删除夹具。
func TestMain(m *testing.M) {
	code := m.Run()
	if fixtureDir != "" {
		_ = os.RemoveAll(fixtureDir)
	}
	os.Exit(code)
}

// BenchmarkScan 测量完整遍历在混合树上一次扫描的耗时。
func BenchmarkScan(b *testing.B) {
	root := sharedTree(b)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sc := New()
		res, err := sc.Scan(ctx, []string{root}, CandidateFloorBytes, Exclusions{}, nil, nil)
		if err != nil {
			b.Fatal(err)
		}
		if res.TotalCount != 2000 {
			b.Fatalf("expected 2000 candidates, got %d", res.TotalCount)
		}
	}
}

// BenchmarkFilter 测量换阈值时的内存重过滤成本（应与树规模无关）。
func BenchmarkFilter(b *testing.B) {
	root := sharedTree(b)
	sc := New()
	if _, err := sc.Scan(context.Background(), []string{root}, CandidateFloorBytes, Exclusions{}, nil, nil); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sc.Filter(CandidateFloorBytes * 2)
	}
}

// TestThresholdOptimization 锁定「结果与初始阈值无关」的语义：
// 无论第一次扫描时用户阈值多高，候选都保留到下限层，Filter 都能回溯。
func TestThresholdOptimization(t *testing.T) {
	root := buildTree(t, t.TempDir(), 3, 3, 1200, 300, CandidateFloorBytes+(1<<20), 8<<10)
	high := CandidateFloorBytes * 2 // 高于所有候选（候选只比下限大 1MiB）

	sc := New()
	res, err := sc.Scan(context.Background(), []string{root}, high, Exclusions{}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.TotalCount != 0 {
		t.Fatalf("expected 0 candidates above %d, got %d", high, res.TotalCount)
	}
	// 调低阈值：不重扫即可回溯出全部 300 个候选。
	if got := sc.Filter(CandidateFloorBytes).TotalCount; got != 300 {
		t.Fatalf("expected 300 candidates after lowering threshold, got %d", got)
	}
	// 仍高于候选时为空。
	if got := sc.Filter(high).TotalCount; got != 0 {
		t.Fatalf("expected 0 candidates above %d, got %d", high, got)
	}
}

// BenchmarkScanWithExclusions 测量配置了排除项后的开销：
// 目录剪枝路径（名称/前缀/保护）在真实设置下会被走到。
func BenchmarkScanWithExclusions(b *testing.B) {
	root := sharedTree(b)
	ctx := context.Background()
	excl := Exclusions{Names: []string{"node_modules", "venv", ".git"}, Paths: []string{filepath.Join(root, "nonexistent")}}
	prot := func(p string) error { return nil } // 允许一切：走到判定但不剪枝
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sc := New()
		if _, err := sc.Scan(ctx, []string{root}, CandidateFloorBytes, excl, prot, nil); err != nil {
			b.Fatal(err)
		}
	}
}
