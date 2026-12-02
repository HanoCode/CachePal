package services

import (
	"context"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/HanoCode/CachePal/internal/core/sysmaint/refresh"
)

// RefreshService 把系统缓存刷新动作暴露给维护页。
// 只接受 core 列出的稳定 ID，命令由后端构造；不删除任何文件。
type RefreshService struct {
	ctx context.Context
}

var _ interface {
	ServiceStartup(context.Context, application.ServiceOptions) error
} = (*RefreshService)(nil)

func (s *RefreshService) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	s.ctx = ctx
	return nil
}

// Actions 返回当前平台的刷新项。
func (s *RefreshService) Actions() []refresh.Action {
	return refresh.Actions()
}

// DiskHealth 返回磁盘健康只读评估（Windows 来自 Get-PhysicalDisk）。
func (s *RefreshService) DiskHealth() refresh.DiskHealth {
	ctx := s.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	return refresh.ReadDiskHealth(ctx)
}

// Run 执行一个刷新项；返回稳定 ID 与可读性结果。
func (s *RefreshService) Run(id string) refresh.Result {
	ctx := s.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	return refresh.Run(ctx, id)
}
