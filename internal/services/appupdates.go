package services

import (
	"context"
	"errors"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/HanoCode/CachePal/internal/core/sysmaint/uninstall"
)

// AppUpdateDTO 是一条应用的更新状态，由后台检查逐条推送。
type AppUpdateDTO struct {
	ID       string `json:"id"`       // 应用安装路径
	Source   string `json:"source"`   // mas | brew | sparkle | electron | ""
	Current  string `json:"current"`  // 已安装版本
	Latest   string `json:"latest"`   // 来源最新版本
	State    string `json:"state"`    // update | current | unknown | error
	Reason   string `json:"reason"`   // no-source | uncomparable | bad-url | network | ...
	NotesURL string `json:"notesUrl"` // 发行说明（仅 https）
	Action   string `json:"action"`   // brew | open-store | open-app | ""
}

// AppUpgradeResultDTO 是一次更新的结果。
type AppUpgradeResultDTO struct {
	ID      string `json:"id"`
	Done    bool   `json:"done"`
	Version string `json:"version"`
	Code    string `json:"code"` // in-use | brew-failed | open-failed | not-checked | busy | unsupported | ""
	Detail  string `json:"detail"`
	Command string `json:"command"` // brew 失败时供用户手动执行的命令
}

// AppUpdateProgressDTO 是更新检查的进度快照。
type AppUpdateProgressDTO struct {
	TaskID  string `json:"taskId"`
	Phase   string `json:"phase"` // scanning | checking | done | cancelled | error
	Done    int    `json:"done"`
	Total   int    `json:"total"`
	Current string `json:"current"`
	Error   string `json:"error,omitempty"`
}

// AppUpdateItemDTO 是逐条推送的更新状态。
type AppUpdateItemDTO struct {
	Progress AppUpdateProgressDTO `json:"progress"`
	Update   AppUpdateDTO         `json:"update"`
}

// AppUpdateDoneDTO 是更新检查结束时的完整结果。
type AppUpdateDoneDTO struct {
	Progress AppUpdateProgressDTO `json:"progress"`
	Updates  []AppUpdateDTO       `json:"updates"`
	Error    string               `json:"error,omitempty"`
}

// appUpdateAction 只由后端在检查时构造；前端只能传 ID。
type appUpdateAction struct {
	kind     string // brew | open-store | open-app
	token    string
	path     string
	url      string
	latest   string
	revision uint64
}

// 平台实现在 init 中注册；绑定方法保持平台无关。
var (
	appUpdateCheckFn   func(context.Context, []string, func(AppUpdateDTO) error) error
	appUpdateUpgradeFn func(context.Context, string, appUpdateAction) AppUpgradeResultDTO
	appUpdateSupportFn func() bool
)

// AppUpdatesService 提供应用更新：扫描已装应用、检查更新、执行更新。
// 检查动作只信任后端自己记录的来源，前端不能传入命令或 URL。
type AppUpdatesService struct {
	ctx      context.Context
	Settings *SettingsService

	mu         sync.Mutex
	scanCancel context.CancelFunc
	scanTaskID string
	last       []AppUpdateDTO
}

var _ interface {
	ServiceStartup(context.Context, application.ServiceOptions) error
} = (*AppUpdatesService)(nil)

func (s *AppUpdatesService) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	s.ctx = ctx
	return nil
}

// Supported 报告当前平台是否支持应用更新检查。
func (s *AppUpdatesService) Supported() bool {
	return appUpdateSupportFn != nil && appUpdateSupportFn()
}

// CachedUpdates 返回上一次完成的检查结果，供快速首屏展示。
func (s *AppUpdatesService) CachedUpdates() []AppUpdateDTO {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]AppUpdateDTO, len(s.last))
	copy(out, s.last)
	return out
}

// StartScan 扫描已安装应用并在后台检查更新，结果通过 appmgr:updates:* 推送。
// 返回 taskID；空字符串表示平台不支持或开关未启用。
func (s *AppUpdatesService) StartScan() string {
	if !s.Supported() || s.Settings == nil || !SettingBool(s.Settings, "sysmaintUninstall") {
		return ""
	}
	apps, err := uninstall.InstalledApps()
	if err != nil || len(apps) == 0 {
		return ""
	}
	paths := make([]string, 0, len(apps))
	for _, a := range apps {
		paths = append(paths, a.Path)
	}
	s.mu.Lock()
	if s.scanCancel != nil {
		s.scanCancel()
	}
	ctx, cancel := context.WithCancel(s.ctx)
	s.scanCancel = cancel
	taskID := newTaskID()
	s.scanTaskID = taskID
	s.mu.Unlock()

	go s.runScan(ctx, taskID, paths)
	return taskID
}

// CancelScan 取消当前更新检查。
func (s *AppUpdatesService) CancelScan() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.scanCancel == nil {
		return false
	}
	s.scanCancel()
	s.scanCancel = nil
	return true
}

func (s *AppUpdatesService) runScan(ctx context.Context, taskID string, paths []string) {
	total := len(paths)
	s.emit("appmgr:updates:start", AppUpdateProgressDTO{TaskID: taskID, Phase: "scanning", Total: total})
	done := 0
	updates := make([]AppUpdateDTO, 0, total)
	emit := func(u AppUpdateDTO) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		s.mu.Lock()
		done++
		s.mu.Unlock()
		updates = append(updates, u)
		s.emit("appmgr:updates:item", AppUpdateItemDTO{
			Progress: AppUpdateProgressDTO{TaskID: taskID, Phase: "checking", Done: done, Total: total, Current: u.ID},
			Update:   u,
		})
		return nil
	}
	err := appUpdateCheckFn(ctx, paths, emit)
	if ctx.Err() != nil {
		s.finishScan(taskID)
		s.emit("appmgr:updates:done", AppUpdateDoneDTO{
			Progress: AppUpdateProgressDTO{TaskID: taskID, Phase: "cancelled", Done: done, Total: total},
			Updates:  updates,
		})
		return
	}
	s.finishScan(taskID)
	phase := "done"
	message := ""
	if err != nil {
		phase, message = "error", err.Error()
	}
	s.mu.Lock()
	s.last = append([]AppUpdateDTO{}, updates...)
	s.mu.Unlock()
	s.emit("appmgr:updates:done", AppUpdateDoneDTO{
		Progress: AppUpdateProgressDTO{TaskID: taskID, Phase: phase, Done: done, Total: total, Error: message},
		Updates:  updates,
		Error:    message,
	})
}

func (s *AppUpdatesService) finishScan(taskID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.scanTaskID == taskID {
		s.scanCancel = nil
		s.scanTaskID = ""
	}
}

// Upgrade 用检查时记录的动作更新应用；只接受应用 ID。
func (s *AppUpdatesService) Upgrade(id string) AppUpgradeResultDTO {
	if !s.Supported() || s.Settings == nil || !SettingBool(s.Settings, "sysmaintUninstall") {
		return AppUpgradeResultDTO{ID: id, Code: "unsupported"}
	}
	if appUpdateUpgradeFn == nil {
		return AppUpgradeResultDTO{ID: id, Code: "unsupported"}
	}
	ctx := s.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	return appUpdateUpgradeFn(ctx, id, appUpdateAction{})
}

func (s *AppUpdatesService) emit(name string, payload interface{}) {
	app := application.Get()
	if app != nil && s.ctx != nil {
		_ = app.Event.Emit(name, payload)
	}
}

var errAppUpdateUnsupported = errors.New("unsupported platform")
