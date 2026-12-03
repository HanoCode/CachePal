package diskanalysis

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// TestSummarizeQuick 锁定快速路径的折算口径：
//   - 索引里查不到的子项必须被丢弃（未知体积不等于 0 字节）；
//   - 结果按体积降序、路径升序稳定排序；
//   - 超出上限时截断到 MaxChildren。
func TestSummarizeQuick(t *testing.T) {
	children := []QuickChild{
		{Path: "/r/a", Name: "a", IsDir: true},
		{Path: "/r/b", Name: "b", IsDir: true},
		{Path: "/r/c", Name: "c"},
		{Path: "/r/d", Name: "d", IsDir: true},
	}
	sizes := []QuickSizes{
		{Bytes: 10, Count: 1, Indexed: true},
		{Bytes: 0, Indexed: false}, // 未索引：必须消失
		{Bytes: 30, Count: 3, Indexed: true},
		{Bytes: 20, Count: 2, Indexed: true},
	}
	got := summarizeQuick(children, sizes, QuickOptions{})
	if len(got) != 3 {
		t.Fatalf("未索引项应被丢弃，期望 3 项，得到 %d", len(got))
	}
	wantOrder := []string{"/r/c", "/r/d", "/r/a"}
	for i, want := range wantOrder {
		if got[i].Path != want {
			t.Fatalf("第 %d 项期望 %s，得到 %s", i, want, got[i].Path)
		}
	}
	if got[0].FileCount != 3 || !got[1].IsDir {
		t.Fatalf("字段未正确带入: %+v", got)
	}

	// 截断
	trunc := summarizeQuick(children, sizes, QuickOptions{MaxChildren: 2})
	if len(trunc) != 2 || trunc[0].Path != "/r/c" {
		t.Fatalf("截断结果不正确: %+v", trunc)
	}

	// sizes 短于 children 时不得越界
	short := summarizeQuick(children, sizes[:1], QuickOptions{})
	if len(short) != 1 {
		t.Fatalf("短 sizes 应只产出 1 项，得到 %d", len(short))
	}
}

// TestScanShallowFull 验证完整逐层展开：直接子项都有体积，且总和等于完整扫描。
func TestScanShallowFull(t *testing.T) {
	dir := t.TempDir()
	for _, sub := range []string{"a", "b"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 3; i++ {
			if err := os.WriteFile(filepath.Join(dir, sub, string(rune('x'+i))+".bin"), make([]byte, 1024*(len(sub)+i+1)), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "top.bin"), make([]byte, 4096), 0o644); err != nil {
		t.Fatal(err)
	}

	sc := &Scanner{Root: dir}
	res, err := sc.ScanShallow(context.Background(), dir, ModeShallowFull)
	if err != nil {
		t.Fatal(err)
	}
	if res.Coverage.QuickPath {
		t.Fatal("完整模式不得标记 QuickPath")
	}
	if len(res.Entries) != 3 {
		t.Fatalf("期望 3 个直接子项，得到 %d", len(res.Entries))
	}
	// 与完整扫描的总量对账。
	full, err := (&Scanner{Root: dir}).Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.TotalBytes != full.TotalBytes {
		t.Fatalf("逐层展开总量 %d 与完整扫描 %d 不一致", res.TotalBytes, full.TotalBytes)
	}
	// 降序排列。
	if res.Entries[0].Bytes < res.Entries[len(res.Entries)-1].Bytes {
		t.Fatal("结果应按照体积降序")
	}
}

// TestScanShallowUnknownMode 未知模式必须报错，而不是悄悄走某个默认路径。
func TestScanShallowUnknownMode(t *testing.T) {
	dir := t.TempDir()
	if _, err := (&Scanner{}).ScanShallow(context.Background(), dir, ShallowMode("bogus")); err == nil {
		t.Fatal("未知模式应返回错误")
	}
}
