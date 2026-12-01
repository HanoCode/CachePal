package services

import (
	"context"
	"testing"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// TestAIAgentsServiceTrashRequiresScan 验证：未扫描时 Trash 拒绝执行；
// 扫描后，清单外的路径被跳过而不是误删。
func TestAIAgentsServiceTrashRequiresScan(t *testing.T) {
	svc := &AIAgentsService{}
	if err := svc.ServiceStartup(context.Background(), application.ServiceOptions{}); err != nil {
		t.Fatal(err)
	}

	res := svc.Trash([]string{"/tmp/whatever"})
	if res.FailedCount == 0 || len(res.Items) == 0 {
		t.Fatalf("未扫描时应拒绝执行，得到 %+v", res)
	}

	// 扫描真实注册表（本机目录即 fixture，缺目录的 agent 自然为空）。
	list := svc.List()
	if len(list.Agents) == 0 {
		t.Fatal("List 应返回注册表里的全部 agent（含未安装）")
	}
	for _, a := range list.Agents {
		if a.Items == nil {
			t.Fatalf("agent %s 的 items 不应为 null", a.Key)
		}
	}

	// 不存在的路径必须被跳过，绝不进入删除管线。
	res2 := svc.Trash([]string{"/definitely/not/in/scan"})
	if res2.SkippedCount != 1 || res2.DeletedCount != 0 {
		t.Fatalf("清单外路径应被跳过: %+v", res2)
	}

	// Undo 未知任务 ID 返回 false。
	if svc.Undo("nope") {
		t.Fatal("未知任务 ID 的 Undo 应返回 false")
	}
}
