package diskanalysis

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSnapshotListUsesLightweightMetadata(t *testing.T) {
	store := &SnapStore{Dir: t.TempDir()}
	snap := &Snapshot{SchemaVersion: SchemaVersion, ID: "test", Root: "/test", ScannedAt: time.Now(), TotalBytes: 42, Dirs: []DirRecord{{Path: "/test", Bytes: 42}}}
	if err := store.Save(snap); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(store.Dir, rootSlug(snap.Root), "test.json")
	// 目录明细不可解析时，列表仍从已经成功写入的轻量旁车索引读取。
	if err := os.WriteFile(path, []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	metas := store.List(snap.Root)
	if len(metas) != 1 || metas[0].TotalBytes != 42 {
		t.Fatalf("元数据列表错误: %+v", metas)
	}
	roots := store.Roots()
	if len(roots) != 1 || roots[0] != snap.Root {
		t.Fatalf("根目录列表错误: %v", roots)
	}
	if _, ok := store.Load(snap.Root, snap.ID); ok {
		t.Fatal("完整读取必须报告损坏")
	}
}

func TestScanRetainsIdentityWithoutFollowupStat(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "a.txt")
	if err := os.WriteFile(path, []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	result, err := (&Scanner{Root: root}).Scan(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Entries) != 1 || result.Entries[0].Identity.IsZero() {
		t.Fatal("文件身份未随扫描结果返回")
	}
	for _, dir := range result.Dirs {
		if dir.Identity.IsZero() {
			t.Fatalf("目录身份缺失: %s", dir.Path)
		}
	}
}
