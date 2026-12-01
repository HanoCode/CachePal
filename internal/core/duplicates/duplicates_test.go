package duplicates

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeFile 写入指定内容的文件。
func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestScanGroupsIdenticalContent(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "a.log"), strings.Repeat("cachepal", 512))
	writeFile(t, filepath.Join(dir, "sub", "b.log"), strings.Repeat("cachepal", 512))
	// 同大小不同内容：采样哈希应排除。
	writeFile(t, filepath.Join(dir, "c.log"), strings.Repeat("otherdir", 512))
	// 独一无二大小：不进桶。
	writeFile(t, filepath.Join(dir, "d.log"), strings.Repeat("x", 100))

	s := New()
	rep, err := s.Scan(context.Background(), []string{dir}, 1024, Exclusions{}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Groups) != 1 {
		t.Fatalf("期望 1 组，得到 %d 组：%+v", len(rep.Groups), rep.Groups)
	}
	g := rep.Groups[0]
	if len(g.Members) != 2 {
		t.Fatalf("期望 2 个成员，得到 %+v", g.Members)
	}
	if g.ReclaimBytes <= 0 {
		t.Fatalf("独立副本保留一份应可释放 >0，得到 %d（hint=%s）", g.ReclaimBytes, g.SharedHint)
	}
	if rep.TotalReclaim != g.ReclaimBytes {
		t.Fatalf("TotalReclaim 汇总不一致：%d != %d", rep.TotalReclaim, g.ReclaimBytes)
	}
	if rep.FilesScanned != 4 {
		t.Fatalf("期望扫描 4 个文件，得到 %d", rep.FilesScanned)
	}
}

func TestNormalizeRootsDropsNested(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "sub")
	got := normalizeRoots([]string{sub, dir, dir})
	if len(got) != 1 || got[0] != dir {
		t.Fatalf("期望只保留外层根 %s，得到 %v", dir, got)
	}
}

func TestScanHardlinkDedup(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "orig.bin")
	writeFile(t, src, strings.Repeat("same", 1024))
	link := filepath.Join(dir, "hard.bin")
	if err := os.Link(src, link); err != nil {
		t.Skip("硬链接不可用：", err)
	}
	// 独立副本（内容相同、inode 不同）。
	writeFile(t, filepath.Join(dir, "copy.bin"), strings.Repeat("same", 1024))

	s := New()
	rep, err := s.Scan(context.Background(), []string{dir}, 1024, Exclusions{}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Groups) != 1 {
		t.Fatalf("期望 1 组，得到 %d", len(rep.Groups))
	}
	// 硬链接两条路径只保留一条 + 独立副本 = 2 个成员。
	if n := len(rep.Groups[0].Members); n != 2 {
		t.Fatalf("硬链接去重后期望 2 个成员，得到 %d：%+v", n, rep.Groups[0].Members)
	}
}

func TestScanProtectedAndValidate(t *testing.T) {
	dir := t.TempDir()
	content := strings.Repeat("dup", 1024)
	keep := filepath.Join(dir, "keep.bin")
	p1 := filepath.Join(dir, "p1.bin")
	p2 := filepath.Join(dir, "p2.bin")
	writeFile(t, keep, content)
	writeFile(t, p1, content)
	writeFile(t, p2, content)

	// p1/p2 在受保护位置（如系统目录模拟）。
	protected := func(p string) error {
		base := filepath.Base(p)
		if base == "p1.bin" || base == "p2.bin" {
			return fmt.Errorf("protected")
		}
		return nil
	}
	s := New()
	rep, err := s.Scan(context.Background(), []string{dir}, 1024, Exclusions{}, protected, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Groups) != 1 {
		t.Fatalf("期望 1 组，得到 %d", len(rep.Groups))
	}
	for _, m := range rep.Groups[0].Members {
		want := PolicyCleanable
		if m.Path != keep {
			want = PolicyProtected
		}
		if m.Policy != want {
			t.Fatalf("%s 期望 %s，得到 %s", m.Path, want, m.Policy)
		}
	}

	// 只删受保护文件 → 拒绝。
	if _, err := rep.ValidateDeletion([]string{p1}); err == nil {
		t.Fatal("删除受保护文件应被拒绝")
	}
	// 删除全部 cleanable 副本（keep 是唯一 cleanable）→ 拒绝。
	if _, err := rep.ValidateDeletion([]string{keep}); err == nil {
		t.Fatal("每组至少保留一个副本：应整批拒绝")
	}
	// 不在报告内的路径 → 拒绝。
	if _, err := rep.ValidateDeletion([]string{filepath.Join(dir, "ghost.bin")}); err == nil {
		t.Fatal("清单外路径应被拒绝")
	}
}

func TestValidateDeletionKeepsOne(t *testing.T) {
	dir := t.TempDir()
	content := strings.Repeat("dup", 1024)
	a := filepath.Join(dir, "a.bin")
	b := filepath.Join(dir, "b.bin")
	c := filepath.Join(dir, "c.bin")
	writeFile(t, a, content)
	writeFile(t, b, content)
	writeFile(t, c, content)

	s := New()
	rep, err := s.Scan(context.Background(), []string{dir}, 1024, Exclusions{}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	// 删 b、c，保留 a → 通过（按调用方顺序返回）。
	valid, err := rep.ValidateDeletion([]string{c, b})
	if err != nil {
		t.Fatalf("合法选择不应拒绝：%v", err)
	}
	if len(valid) != 2 || valid[0] != c || valid[1] != b {
		t.Fatalf("有效路径去重保序异常：%v", valid)
	}
	// 全删 → 拒绝。
	if _, err := rep.ValidateDeletion([]string{a, b, c}); err == nil {
		t.Fatal("全选一组应被拒绝")
	}
}

func TestScanExclusions(t *testing.T) {
	dir := t.TempDir()
	content := strings.Repeat("dup", 1024)
	sub := filepath.Join(dir, "skipme")
	writeFile(t, filepath.Join(sub, "a.bin"), content)
	writeFile(t, filepath.Join(sub, "b.bin"), content)
	writeFile(t, filepath.Join(dir, "skipname.bin"), content)
	writeFile(t, filepath.Join(dir, "x.bin"), content)

	s := New()
	excl := Exclusions{Paths: []string{sub}, Names: []string{"skipname.bin"}}
	rep, err := s.Scan(context.Background(), []string{dir}, 1024, excl, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	// 只剩 x.bin 一个候选 → 无分组；skipme 目录被整棵剪枝（内部文件不计数），
	// 只有 skipname.bin 计入跳过。
	if len(rep.Groups) != 0 {
		t.Fatalf("排除后不应有分组，得到 %+v", rep.Groups)
	}
	if rep.SkippedCount != 1 {
		t.Fatalf("期望跳过计数 1，得到 %d", rep.SkippedCount)
	}
}

func TestScanCancel(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "a.bin"), strings.Repeat("dup", 1024))
	writeFile(t, filepath.Join(dir, "b.bin"), strings.Repeat("dup", 1024))

	s := New()
	s.Cancel()
	if _, err := s.Scan(context.Background(), []string{dir}, 1024, Exclusions{}, nil, nil); err == nil {
		t.Fatal("取消后应返回错误")
	}
}
