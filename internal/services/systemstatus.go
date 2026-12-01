package services

import "github.com/HanoCode/CachePal/internal/core/sysstatus"

// SystemStatusService 把系统状态采样暴露给前端。采样器在构造时创建一次，
// CPU 增量、网络速率与电池缓存都由它持有；服务层不重写指标计算。
type SystemStatusService struct {
	sampler *sysstatus.Sampler
}

func NewSystemStatusService() *SystemStatusService {
	return &SystemStatusService{sampler: sysstatus.NewSampler()}
}

// Snapshot 返回一次完整读数，首页与菜单栏共用（建议 2 秒一次）。
func (s *SystemStatusService) Snapshot() sysstatus.Sample {
	if s.sampler == nil {
		return sysstatus.Sample{}
	}
	return s.sampler.Snapshot()
}

// MachineInfo 返回机器静态信息，首次进入页面时读取一次。
func (s *SystemStatusService) MachineInfo() sysstatus.MachineInfo {
	if s.sampler == nil {
		return sysstatus.MachineInfo{Displays: []sysstatus.DisplayInfo{}}
	}
	return s.sampler.MachineInfo()
}
