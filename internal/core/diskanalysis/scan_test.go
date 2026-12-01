package diskanalysis

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// writeTree 构造一棵测试目录树并返回根路径。
func writeTree(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	mk := func(rel, content string) string {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if content == "" {
			if err := os.Mkdir(p, 0o755); err != nil && !os.IsExist(err) {
				t.Fatal(err)
			}
			return p
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	mk("a.txt", "hello")                      // 根下文件
	mk("big.bin", string(make([]byte, 8192))) // 根下大文件
	mk("dir1/x.txt", "x")
	mk("dir1/dir2/y.txt", "yy")
	mk("empty", "") // 空目录
	return root
}

func TestScanAggregates(t *testing.T) {
	root := writeTree(t)
	res, err := (&Scanner{Root: root}).Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// 扫描器会把根路径解析为真实路径（macOS /var → /private/var）。
	if want, _ := filepath.EvalSymlinks(root); res.Root != filepath.Clean(want) {
		t.Fatalf("root = %q, want %q", res.Root, want)
	}
	if res.TotalBytes <= 0 {
		t.Fatalf("TotalBytes = %d, want > 0", res.TotalBytes)
	}
	if res.Coverage.Total() != 0 {
		t.Fatalf("coverage = %+v, want zero", res.Coverage)
	}
	// 条目按字节降序；目录条目带 IsDir 与聚合。
	var foundDir1 bool
	for _, e := range res.Entries {
		if e.Name == "dir1" {
			foundDir1 = true
			if !e.IsDir {
				t.Fatal("dir1 应为目录条目")
			}
			if e.Bytes < res.Entries[0].Bytes && e.Name != "big.bin" {
				// 仅校验降序整体性，单条不做强断言
			}
			if e.FileCount != 2 { // x.txt + y.txt
				t.Fatalf("dir1.FileCount = %d, want 2", e.FileCount)
			}
		}
	}
	if !foundDir1 {
		t.Fatal("根条目缺少 dir1")
	}
	for i := 1; i < len(res.Entries); i++ {
		if res.Entries[i-1].Bytes < res.Entries[i].Bytes {
			t.Fatalf("条目未按字节降序: %v", res.Entries)
		}
	}
	if res.Hierarchy == nil || res.Hierarchy.Path != res.Root {
		t.Fatal("层级树根节点缺失")
	}
	if len(res.Dirs) == 0 || res.Dirs[0].Path != res.Root {
		t.Fatal("快照目录列表应按路径排序且包含根")
	}
	// 空目录应出现在条目与快照里。
	var foundEmpty bool
	for _, e := range res.Entries {
		if e.Name == "empty" {
			foundEmpty = true
			if e.Bytes != 0 || e.FileCount != 0 {
				t.Fatalf("空目录聚合应为 0，得到 %d/%d", e.Bytes, e.FileCount)
			}
		}
	}
	if !foundEmpty {
		t.Fatal("根条目缺少空目录")
	}
}

func TestScanHardlinkDedup(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "f1")
	if err := os.WriteFile(src, []byte("shared-content"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "f2")
	if err := os.Link(src, link); err != nil {
		t.Skipf("平台不支持硬链接: %v", err)
	}
	res, err := (&Scanner{Root: root}).Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	info, _ := os.Lstat(src)
	want := allocatedBytes(info)
	if res.TotalBytes != want {
		t.Fatalf("TotalBytes = %d, want %d（硬链接只计一次）", res.TotalBytes, want)
	}
}

func TestScanSkipsSymlinks(t *testing.T) {
	root := writeTree(t)
	inside := filepath.Join(root, "dir1")
	target := filepath.Join(root, "escaped.txt")
	if err := os.WriteFile(target, []byte("outside"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(inside, "leak")); err != nil {
		t.Skipf("平台不支持符号链接: %v", err)
	}
	res, err := (&Scanner{Root: root}).Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.Coverage.LinkOrMount != 1 {
		t.Fatalf("LinkOrMount = %d, want 1", res.Coverage.LinkOrMount)
	}
	for _, e := range res.Entries {
		if e.Name == "dir1" {
			// dir1 的聚合不得包含符号链接目标的字节数（目录自身占用除外）。
			info, _ := os.Lstat(inside)
			_ = info
			if e.Bytes >= 4096+int64(len("outside")) && e.FileCount != 2 {
				t.Fatalf("符号链接被跟随: FileCount=%d", e.FileCount)
			}
		}
	}
}

func TestScanCancelled(t *testing.T) {
	root := writeTree(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := (&Scanner{Root: root}).Scan(ctx); err == nil {
		t.Fatal("取消的扫描应返回错误")
	}
}

// stubIndex 可控的目录缓存桩。
type stubIndex struct {
	mu       sync.Mutex
	lookup   map[string][2]int64
	puts     []string
	scanStrt time.Time
}

func (s *stubIndex) Lookup(dir string) (int64, int, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if v, ok := s.lookup[dir]; ok {
		return v[0], int(v[1]), true
	}
	return 0, 0, false
}

func (s *stubIndex) Put(dir string, bytes int64, count int, scanStarted time.Time) {
	s.mu.Lock()
	s.puts = append(s.puts, dir)
	s.scanStrt = scanStarted
	s.mu.Unlock()
}

func TestScanDirIndexCache(t *testing.T) {
	root := writeTree(t)
	// 目录缓存的键使用解析后的真实路径（与扫描器一致）。
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	dir1 := filepath.Join(root, "dir1")
	idx := &stubIndex{lookup: map[string][2]int64{dir1: {12345, 7}}}
	res, err := (&Scanner{Root: root, DirIndex: idx}).Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// dir1 命中缓存：其聚合就是桩值，内部文件不再计入。
	var dir1Entry *EntryInfo
	for i := range res.Entries {
		if res.Entries[i].Name == "dir1" {
			dir1Entry = &res.Entries[i]
		}
	}
	if dir1Entry == nil || dir1Entry.Bytes != 12345 || dir1Entry.FileCount != 7 {
		t.Fatalf("dir1 缓存命中未生效: %+v", dir1Entry)
	}
	// 实际遍历过的子目录应回填缓存；命中目录与根目录不 Put
	// （根必须每次展开才能得到条目列表）。
	idx.mu.Lock()
	putSet := map[string]bool{}
	for _, p := range idx.puts {
		putSet[p] = true
	}
	idx.mu.Unlock()
	if putSet[dir1] {
		t.Fatal("缓存命中的目录不应 Put")
	}
	if putSet[root] {
		t.Fatal("根目录不应回填缓存")
	}
	if !putSet[filepath.Join(root, "empty")] {
		t.Fatal("实际遍历的子目录应回填缓存")
	}
}

func TestScanHierarchyBounds(t *testing.T) {
	root := t.TempDir()
	// 单层 70 个子目录：层级树应截到 HierarchyMaxChildren。
	for i := 0; i < 70; i++ {
		if err := os.Mkdir(filepath.Join(root, "d"+twoDigits(i)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	res, err := (&Scanner{Root: root}).Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Hierarchy.Children) != HierarchyMaxChildren {
		t.Fatalf("children = %d, want %d", len(res.Hierarchy.Children), HierarchyMaxChildren)
	}
}

func twoDigits(i int) string {
	// 四位零填充：i 可远超 99，不能按位累加（会溢出产生重名）。
	return fmt.Sprintf("%04d", i)
}

func TestProgressThrottleAndFinal(t *testing.T) {
	root := t.TempDir()
	// 30 个文件，注入的时钟每次调用前进 50ms：节流后事件数应远小于文件数。
	var clock int64
	mu := sync.Mutex{}
	scan := &Scanner{
		Root: root,
		Now:  func() time.Time { mu.Lock(); defer mu.Unlock(); clock += 50; return time.UnixMilli(clock) },
	}
	var mu2 sync.Mutex
	events := []Progress{}
	scan.Progress = func(p Progress) { mu2.Lock(); events = append(events, p); mu2.Unlock() }
	for i := 0; i < 30; i++ {
		if err := os.WriteFile(filepath.Join(root, twoDigits(i)+".txt"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := scan.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	mu2.Lock()
	defer mu2.Unlock()
	if len(events) == 0 {
		t.Fatal("没有进度事件")
	}
	last := events[len(events)-1]
	if !last.Finished || last.FilesChecked != 30 {
		t.Fatalf("结束状态缺失或不完整: %+v", last)
	}
	if len(events) > 15 {
		t.Fatalf("进度事件未节流: %d 个", len(events))
	}
}

func TestSessionRemainder(t *testing.T) {
	root := t.TempDir()
	for i := 0; i < VisibleEntryLimit+30; i++ {
		if err := os.WriteFile(filepath.Join(root, twoDigits(i)+".txt"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	res, err := (&Scanner{Root: root}).Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	res.ScanID = "s1"
	sess := NewSession()
	sess.Put(res)
	if _, ok := sess.Get("s1"); !ok {
		t.Fatal("会话未命中")
	}
	page, total, ok := sess.Remainder("s1", 0, 20)
	if !ok || total != 30 || len(page) != 20 {
		t.Fatalf("余量分页异常: ok=%v total=%d len=%d", ok, total, len(page))
	}
	page2, _, _ := sess.Remainder("s1", 20, 20)
	if len(page2) != 10 {
		t.Fatalf("第二页应只剩 10 条，得到 %d", len(page2))
	}
	if len(res.Entries) != VisibleEntryLimit+30 {
		t.Fatalf("完整条目数不符: %d", len(res.Entries))
	}
}

func TestSnapshotDiff(t *testing.T) {
	base := &Snapshot{
		SchemaVersion: SchemaVersion, ID: "a", Root: "/tmp/r",
		ScannedAt: time.UnixMilli(1000), TotalBytes: 1000,
		Dirs: []DirRecord{
			{Path: "/tmp/r", Bytes: 1000},
			{Path: "/tmp/r/grow", Bytes: 300, FileCount: 3},
			{Path: "/tmp/r/gone", Bytes: 200, FileCount: 2},
			{Path: "/tmp/r/same", Bytes: 100, FileCount: 1},
		},
	}
	cur := &Snapshot{
		SchemaVersion: SchemaVersion, ID: "b", Root: "/tmp/r",
		ScannedAt: time.UnixMilli(2000), TotalBytes: 1500,
		Dirs: []DirRecord{
			{Path: "/tmp/r", Bytes: 1500},
			{Path: "/tmp/r/grow", Bytes: 500, FileCount: 5},
			{Path: "/tmp/r/new", Bytes: 400, FileCount: 4},
			{Path: "/tmp/r/same", Bytes: 100, FileCount: 1},
		},
	}
	d, ok := DiffSnapshots(base, cur)
	if !ok {
		t.Fatal("diff 失败")
	}
	if d.TotalDeltaBytes != 500 || d.AddedCount != 1 || d.RemovedCount != 1 || d.ChangedCount != 1 {
		t.Fatalf("统计不符: %+v", d)
	}
	if len(d.Dirs) != 3 {
		t.Fatalf("应只包含变化的 3 条目录: %v", d.Dirs)
	}
	// 按 |delta| 降序：removed(200) < grow(+200) < new(+400)。
	if d.Dirs[0].Path != "/tmp/r/new" || !d.Dirs[0].Added {
		t.Fatalf("排序不符: %+v", d.Dirs)
	}
	// 版本不匹配拒绝。
	bad := *base
	bad.SchemaVersion = 99
	if _, ok := DiffSnapshots(&bad, cur); ok {
		t.Fatal("版本不匹配应返回 false")
	}
	// 根不同拒绝。
	other := *cur
	other.Root = "/elsewhere"
	if _, ok := DiffSnapshots(base, &other); ok {
		t.Fatal("根不同应返回 false")
	}
}

func TestSnapStoreRoundtripAndPrune(t *testing.T) {
	store := &SnapStore{Dir: t.TempDir()}
	root := "/tmp/prune"
	for i := 0; i < SnapshotsPerRoot+3; i++ {
		snap := &Snapshot{
			SchemaVersion: SchemaVersion, ID: twoDigits(i), Root: root,
			ScannedAt: time.UnixMilli(int64(i + 1)), TotalBytes: int64(i),
			Dirs: []DirRecord{{Path: root, Bytes: int64(i)}},
		}
		if err := store.Save(snap); err != nil {
			t.Fatal(err)
		}
		// 让 ScannedAt 严格递增（毫秒内多次保存）。
		time.Sleep(2 * time.Millisecond)
	}
	metas := store.List(root)
	if len(metas) != SnapshotsPerRoot {
		t.Fatalf("修剪后应剩 %d 份，得到 %d", SnapshotsPerRoot, len(metas))
	}
	if metas[0].ID != twoDigits(SnapshotsPerRoot+2) {
		t.Fatalf("最新应为 %s，得到 %s", twoDigits(SnapshotsPerRoot+2), metas[0].ID)
	}
	snap, ok := store.Load(root, metas[0].ID)
	if !ok || snap.ID != metas[0].ID {
		t.Fatal("按 ID 读取失败")
	}
	if _, ok := store.Load(root, "../escape"); ok {
		t.Fatal("非法 ID 应被拒绝")
	}
	if got := store.List("/other"); len(got) != 0 {
		t.Fatalf("其他根路径应为空: %v", got)
	}
}

func TestRootSlugStable(t *testing.T) {
	a, b := rootSlug("/Users/x"), rootSlug("/Users/x")
	if a != b {
		t.Fatalf("同路径 slug 不稳定: %q vs %q", a, b)
	}
	if a == rootSlug("/Users/y") {
		t.Fatal("不同路径 slug 相同")
	}
	if strings.ContainsAny(a, "/") {
		t.Fatalf("slug 含分隔符: %q", a)
	}
}
