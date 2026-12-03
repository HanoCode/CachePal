package services

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/HanoCode/CachePal/internal/core/diskanalysis"
	"github.com/HanoCode/CachePal/internal/core/trash"
)

// TestShallowDrillDownThenDelete 复现「快速下钻后立刻删除」的完整链路。
//
// 背景：逐层展开（ScanShallow）不建立会话，前端沿用旧 scanId 发起删除。
// 期望行为（fail-closed）：后端仍然校验路径必须属于该会话、大小未变、
// 身份未漂移；不属于会话的路径一律跳过并给出可读原因，绝不猜测放行。
func TestShallowDrillDownThenDelete(t *testing.T) {
	if !trash.New().Available() {
		t.Skip("回收站不可用：本机无法验证真实移动")
	}
	svc := newDiskService(t, true)
	if err := svc.ServiceStartup(context.Background(), application.ServiceOptions{}); err != nil {
		t.Fatal(err)
	}

	root := t.TempDir()
	target := filepath.Join(root, "big-dir")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "payload.bin"), make([]byte, 64<<10), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1) 后台完整扫描建立会话。
	full, err := (&diskanalysis.Scanner{Root: root}).Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	full.ScanID = "full-scan"
	svc.session.Put(full)
	svc.storeDiskSession(full)

	// 2) 逐层展开（完整模式，跨平台可用）：确认条目可见。
	shallow, err := svc.ScanShallow(root, "shallow")
	if err != nil {
		t.Fatal(err)
	}
	if len(shallow.Entries) != 1 || shallow.Entries[0].Path != target {
		t.Fatalf("逐层展开结果异常: %+v", shallow.Entries)
	}

	// 3) 用同一个 scanId 删除：属于会话且未变化的目录应被接受。
	got := svc.Delete("full-scan", []string{target})
	if got.DeletedCount != 1 {
		t.Fatalf("会话内目录应可删除，得到 %+v", got.Items)
	}
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Fatal("目录应已被移走")
	}
}

// TestShallowDeleteRejectsForeignPath 不属于会话的路径必须被跳过（fail-closed），
// 即使它在磁盘上真实存在、且大小恰好相同。
func TestShallowDeleteRejectsForeignPath(t *testing.T) {
	svc := newDiskService(t, true)
	if err := svc.ServiceStartup(context.Background(), application.ServiceOptions{}); err != nil {
		t.Fatal(err)
	}

	root := t.TempDir()
	inside := filepath.Join(root, "inside")
	outside := filepath.Join(t.TempDir(), "outside")
	for _, d := range []string{inside, outside} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "f.bin"), make([]byte, 4096), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	full, err := (&diskanalysis.Scanner{Root: root}).Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	full.ScanID = "s2"
	svc.session.Put(full)
	svc.storeDiskSession(full)

	got := svc.Delete("s2", []string{outside})
	if got.SkippedCount != 1 || got.Items[0].Note != "路径不在扫描结果中" {
		t.Fatalf("会话外路径应被拒绝，得到 %+v", got.Items)
	}
	if _, err := os.Lstat(outside); err != nil {
		t.Fatal("被拒绝的路径不得被改动")
	}
}
