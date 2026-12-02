package largefiles

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// bigFile 用 Truncate 制造指定逻辑大小的稀疏文件（不实际写盘，测试快）。
func bigFile(t *testing.T, dir, name string, size int64) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(p, size); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestScanFloorAndFilter(t *testing.T) {
	dir := t.TempDir()
	// 55MiB 与 70MiB 两个候选；用户阈值 100MiB 不落盘重扫即可回溯。
	bigFile(t, dir, "a.bin", 55<<20)
	bigFile(t, dir, "b.bin", 70<<20)
	// 低于硬下限的文件永不保留。
	bigFile(t, dir, "small.bin", 10<<20)

	s := New()
	res, err := s.Scan(context.Background(), []string{dir}, 100<<20, Exclusions{}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	// 阈值 100MiB：结果为空，但 55/70MiB 都已保留在下限层。
	if len(res.Entries) != 0 || res.TotalCount != 0 {
		t.Fatalf("期望空结果，得到 %d 项", len(res.Entries))
	}
	// 阈值降到 60MiB：不重扫直接过滤出 70MiB 文件。
	res = s.Filter(60 << 20)
	if res.TotalCount != 1 || len(res.Entries) != 1 || res.Entries[0].Name != "b.bin" {
		t.Fatalf("期望 1 项 b.bin，得到 %+v", res.Entries)
	}
	// 阈值降到下限：两项都返回，按大小降序。
	res = s.Filter(CandidateFloorBytes)
	if res.TotalCount != 2 || res.Entries[0].Name != "b.bin" || res.Entries[1].Name != "a.bin" {
		t.Fatalf("期望 2 项降序，得到 %+v", res.Entries)
	}
	if res.Entries[0].ParentPath != dir || res.Entries[0].Size != 70<<20 {
		t.Fatalf("条目字段不正确： %+v", res.Entries[0])
	}
}

func TestScanTruncated(t *testing.T) {
	dir := t.TempDir()
	// 制造 ResultLimit+10 个下限级候选不可行（太慢），改为临时缩小上限验证。
	orig := ResultLimit
	defer func() { ResultLimit = orig }()
	ResultLimit = 3
	for _, n := range []string{"1", "2", "3", "4", "5"} {
		bigFile(t, dir, n+".bin", 51<<20)
	}
	s := New()
	res, err := s.Scan(context.Background(), []string{dir}, CandidateFloorBytes, Exclusions{}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Truncated || res.ReturnedCount != 3 || res.TotalCount != 5 {
		t.Fatalf("期望截断 3/5，得到 truncated=%v returned=%d total=%d", res.Truncated, res.ReturnedCount, res.TotalCount)
	}
}

func TestScanExclusionsAndProtected(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "skipme")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	bigFile(t, sub, "x.bin", 52<<20)        // 排除目录内，不应出现
	bigFile(t, dir, "y.bin", 52<<20)        // 正常
	bigFile(t, dir, "z.bin", 52<<20)        // protected 命中，跳过
	bigFile(t, dir, "skipname.bin", 52<<20) // 名称排除

	s := New()
	excl := Exclusions{Paths: []string{sub}, Names: []string{"skipname.bin"}}
	protected := func(p string) error {
		if filepath.Base(p) == "z.bin" {
			return errProtected{}
		}
		return nil
	}
	res, err := s.Scan(context.Background(), []string{dir}, CandidateFloorBytes, excl, protected, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.TotalCount != 1 || res.Entries[0].Name != "y.bin" {
		t.Fatalf("期望只剩 y.bin，得到 %+v", res.Entries)
	}
	// z.bin 受保护 + skipname.bin 名称排除，均计入跳过数。
	if res.SkippedCount != 2 {
		t.Fatalf("跳过应计数 2，得到 %d", res.SkippedCount)
	}
}

type errProtected struct{}

func (errProtected) Error() string { return "protected" }

func TestScanCancel(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "sub")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	bigFile(t, sub, "x.bin", 52<<20)

	s := New()
	s.Cancel()
	_, err := s.Scan(context.Background(), []string{dir}, CandidateFloorBytes, Exclusions{}, nil, nil)
	if err == nil {
		t.Fatal("取消后应返回错误")
	}
	// 取消前已遍历的部分仍可作为会话候选被 Filter 取出（此处恰好全部跳过）。
	_ = s.Filter(CandidateFloorBytes)
}

func TestNormalizeRoots(t *testing.T) {
	home, _ := os.UserHomeDir()
	got := normalizeRoots([]string{"~/Documents", "~/Documents", "  ", "rel"})
	want := filepath.Join(home, "Documents")
	found := false
	for _, r := range got {
		if r == want {
			found = true
		}
		if filepath.IsAbs(r) == false && r != "" {
			t.Fatalf("相对路径应绝对化，得到 %q", r)
		}
	}
	if !found {
		t.Fatalf("~ 展开失败，得到 %v", got)
	}
}

// 嵌套根剔除：父目录在列表中时子目录不再重复扫描。
func TestNormalizeRootsExcludesNested(t *testing.T) {
	dir := t.TempDir()
	child := filepath.Join(dir, "child")
	if err := os.MkdirAll(child, 0o755); err != nil {
		t.Fatal(err)
	}
	got := normalizeRoots([]string{dir, child})
	if len(got) != 1 {
		t.Fatalf("子根应被剔除，得到 %v", got)
	}
	if got[0] != dir {
		t.Fatalf("应保留父根 %q，得到 %q", dir, got[0])
	}
}

// 同一文件经多条根路径可达时只计一次（inode 去重）。
func TestScanDeduplicatesSameInode(t *testing.T) {
	dirA := t.TempDir()
	dirB := t.TempDir()
	big := make([]byte, CandidateFloorBytes)
	for i := range big {
		big[i] = byte(i)
	}
	pa := filepath.Join(dirA, "a.bin")
	pb := filepath.Join(dirB, "b.bin")
	if err := os.WriteFile(pa, big, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(pa, pb); err != nil {
		t.Fatal(err)
	}

	s := New()
	res, err := s.Scan(context.Background(), []string{dirA, dirB}, CandidateFloorBytes, Exclusions{}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.TotalCount != 1 {
		t.Fatalf("symlink 目标与源只应计一次，TotalCount=%d", res.TotalCount)
	}
}
