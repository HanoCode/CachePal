package services

import (
	"context"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/HanoCode/CachePal/internal/core/sysmaint/slim"
)

// SlimItemDTO 直通 core.Item。
type SlimItemDTO struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Warning     string `json:"warning"`
	SizeBytes   int64  `json:"sizeBytes,omitempty"`
	StatusText  string `json:"statusText"`
	Guide       string `json:"guide"` // 官方命令原文；前端「复制命令」只复制不执行
	Analyzing   bool   `json:"analyzing"`
	// VHDs 是发现的虚拟磁盘清单（仅 wsl2vhdx 条目，其余条目为空）。
	VHDs []SlimVHDDiskDTO `json:"vhds,omitempty"`
}

// SlimVHDDiskDTO 一块虚拟磁盘（路径 + 宿主机文件占用）。
type SlimVHDDiskDTO struct {
	Path      string `json:"path"`
	SizeBytes int64  `json:"sizeBytes"`
}

// SlimListDTO 清单响应。
type SlimListDTO struct {
	Denied bool          `json:"denied"`
	Items  []SlimItemDTO `json:"items"`
}

// SlimWinSxSDTO 是 WinSxS 分析完成的事件载荷。
type SlimWinSxSDTO struct {
	OK         bool   `json:"ok"`
	StatusText string `json:"statusText"`
	SizeBytes  int64  `json:"sizeBytes,omitempty"`
}

// SlimService 提供系统瘦身条目测量（系统维护模块 M5，仅 Windows）。
// 全部 measure_only：不代跑任何开关/清理命令，Guide 只供复制。
type SlimService struct {
	ctx      context.Context
	Settings *SettingsService
}

var _ interface {
	ServiceStartup(context.Context, application.ServiceOptions) error
} = (*SlimService)(nil)

// ServiceStartup 保存 ctx（事件推送用）。
func (s *SlimService) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	s.ctx = ctx
	return nil
}

// List 返回瘦身条目；winsxs 后台分析完成时经事件 `sysmaint:winsxs-ready` 补推。
func (s *SlimService) List() SlimListDTO {
	if s.Settings == nil || !SettingBool(s.Settings, "sysmaintSlim") {
		return SlimListDTO{Denied: true}
	}
	items := slim.Items()
	out := make([]SlimItemDTO, 0, len(items))
	needAnalyze := false
	for _, it := range items {
		// Analyzing=true 且非正在跑 = 缓存过期需要后台触发一次分析。
		if it.ID == slim.ItemWinSxS && it.Analyzing {
			needAnalyze = true
		}
		out = append(out, SlimItemDTO{
			ID:          string(it.ID),
			Name:        it.Name,
			Description: it.Description,
			Warning:     it.Warning,
			SizeBytes:   it.SizeBytes,
			StatusText:  it.StatusText,
			Guide:       it.Guide,
			Analyzing:   it.Analyzing,
			VHDs:        slimVHDs(it.VHDs),
		})
	}
	if needAnalyze {
		s.startWinSxSAnalyze()
	}
	return SlimListDTO{Items: out}
}

// AnalyzeWinSxS 前端显式触发一次 WinSxS 分析（如「重新分析」按钮）。
// 已有分析在跑时返回 analyzing 状态（不重复触发）。
func (s *SlimService) AnalyzeWinSxS() SlimWinSxSDTO {
	if s.Settings == nil || !SettingBool(s.Settings, "sysmaintSlim") {
		return SlimWinSxSDTO{OK: false, StatusText: "系统瘦身未启用"}
	}
	s.startWinSxSAnalyze()
	return SlimWinSxSDTO{OK: true, StatusText: "分析已启动，完成后自动更新"}
}

// CancelWinSxSAnalyze 中断进行中的 WinSxS 分析（杀掉 DISM 只读分析进程）。
// 取消后不发事件、不更新结果，前端自行把「分析中」标记复位。
func (s *SlimService) CancelWinSxSAnalyze() bool {
	return slim.CancelWinSxSAnalyze()
}

// slimVHDs 把 core 的虚拟磁盘清单映射为 DTO（空清单保持 nil，前端 omitempty）。
func slimVHDs(disks []slim.VHDDisk) []SlimVHDDiskDTO {
	if len(disks) == 0 {
		return nil
	}
	out := make([]SlimVHDDiskDTO, len(disks))
	for i, d := range disks {
		out[i] = SlimVHDDiskDTO{Path: d.Path, SizeBytes: d.SizeBytes}
	}
	return out
}

// startWinSxSAnalyze 非阻塞触发分析并把结果经事件推给前端。
func (s *SlimService) startWinSxSAnalyze() {
	slim.StartWinSxSAnalyze(func(res slim.WinSxSResult) {
		app := application.Get()
		if app == nil || s.ctx == nil {
			return
		}
		_ = app.Event.Emit("sysmaint:winsxs-ready", SlimWinSxSDTO{
			OK:         res.OK,
			StatusText: res.StatusText,
			SizeBytes:  res.SizeBytes,
		})
	})
}
