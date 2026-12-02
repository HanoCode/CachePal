package services

import (
	"context"
	"log"
	"os"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/HanoCode/CachePal/internal/update"
)

// autoCheckEvery 是自动检查更新的间隔：每天一次。
const autoCheckEvery = 24 * time.Hour

// UpdateStatusDTO 是前端更新弹窗与顶栏角标需要的全部状态。
// State 取值：idle（尚未检查）、checking、latest（已是最新）、found（发现新版本，未下载）、
// downloading、ready（已下载，可重启更新）、error、dev（开发构建）。
type UpdateStatusDTO struct {
	State         string `json:"state"`
	Current       string `json:"current"`
	Latest        string `json:"latest"`
	Notes         string `json:"notes"`
	ReleaseURL    string `json:"releaseUrl"`
	Done          int64  `json:"done"`
	Total         int64  `json:"total"`
	Error         string `json:"error"`
	CheckedAt     string `json:"checkedAt"`
	CanSelfUpdate bool   `json:"canSelfUpdate"`
}

// UpdateService 负责检查、下载和安装新版本。
// 前端通过 Status 轮询进度，不依赖事件推送。
type UpdateService struct {
	Settings *SettingsService

	mu        sync.Mutex
	applyMu   sync.Mutex
	st        UpdateStatusDTO
	latest    *update.Release
	staged    string
	checkedAt time.Time
}

// ServiceStartup 在应用启动时清理旧版本文件，并在启动 5 秒后自动检查一次，之后每天检查一次。
// 是否自动检查由设置 autoCheckUpdates 决定。
func (s *UpdateService) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	update.RemoveOld()
	go func() {
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}
		s.autoCheck()
		ticker := time.NewTicker(autoCheckEvery)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.autoCheck()
			}
		}
	}()
	return nil
}

func (s *UpdateService) autoCheck() {
	if s.Settings == nil || !s.Settings.LoadSettings().AutoCheckUpdates {
		return
	}
	s.Check()
}

// Status 返回当前更新状态，供前端轮询。
func (s *UpdateService) Status() UpdateStatusDTO {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snapshotLocked()
}

// snapshotLocked 组装返回给前端的状态；调用方需持有锁。
func (s *UpdateService) snapshotLocked() UpdateStatusDTO {
	out := s.st
	out.Current = update.Version
	out.CanSelfUpdate = update.CanReplace()
	if !s.checkedAt.IsZero() {
		out.CheckedAt = s.checkedAt.Format(time.RFC3339)
	}
	return out
}

// Check 向更新源询问最新版本。发现新版本且本机可自动替换时，会自动开始下载。
func (s *UpdateService) Check() UpdateStatusDTO {
	s.mu.Lock()
	if s.st.State == "checking" || s.st.State == "downloading" || s.st.State == "ready" {
		out := s.snapshotLocked()
		s.mu.Unlock()
		return out
	}
	s.st.State = "checking"
	s.st.Error = ""
	s.mu.Unlock()

	if !update.Released(update.Version) {
		s.mu.Lock()
		s.st.State = "dev"
		s.checkedAt = time.Now()
		out := s.snapshotLocked()
		s.mu.Unlock()
		return out
	}

	rel, err := update.Latest(context.Background())

	s.mu.Lock()
	defer s.mu.Unlock()
	s.checkedAt = time.Now()
	if err != nil {
		log.Println("update:", err)
		s.st.State = "error"
		s.st.Error = err.Error()
		return s.snapshotLocked()
	}
	if !update.Newer(rel.Version, update.Version) {
		s.latest = nil
		s.st.State = "latest"
		s.st.Latest, s.st.Notes, s.st.ReleaseURL = rel.Version, "", rel.URL
		return s.snapshotLocked()
	}
	s.latest = rel
	s.st.Latest, s.st.Notes, s.st.ReleaseURL = rel.Version, rel.Notes, rel.URL
	s.st.State = "found"
	s.st.Done, s.st.Total = 0, 0
	if update.CanReplace() {
		s.startDownloadLocked()
	}
	return s.snapshotLocked()
}

// Download 下载已发现的新版本。下载在后台进行，用 Status 查看进度。
func (s *UpdateService) Download() UpdateStatusDTO {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.st.State == "found" && s.latest != nil {
		s.startDownloadLocked()
	}
	return s.snapshotLocked()
}

// startDownloadLocked 切换到下载中状态并在后台下载；调用方需持有锁。
func (s *UpdateService) startDownloadLocked() {
	rel := s.latest
	s.st.State, s.st.Done, s.st.Total, s.st.Error = "downloading", 0, 0, ""
	go s.runDownload(rel)
}

func (s *UpdateService) runDownload(rel *update.Release) {
	staged, err := update.Stage(context.Background(), rel, func(done, total int64) {
		s.mu.Lock()
		s.st.Done, s.st.Total = done, total
		s.mu.Unlock()
	})

	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		log.Println("update:", err)
		s.st.State = "error"
		s.st.Error = err.Error()
		return
	}
	s.staged = staged
	s.st.State = "ready"
}

// Apply 安装已下载的新版本并重启。成功时返回空字符串，随后程序退出。
// applyMu 保证同一时刻只有一个安装进程，避免并发重启冲突。
func (s *UpdateService) Apply() string {
	s.applyMu.Lock()
	defer s.applyMu.Unlock()

	s.mu.Lock()
	if s.st.State != "ready" || s.staged == "" {
		s.mu.Unlock()
		return trText(langOfSettings(s.Settings), "update.noPending")
	}
	staged := s.staged
	s.mu.Unlock()

	// 安装前先取得本程序路径，用于安装后重新启动。
	self, err := update.Self()
	if err != nil {
		return err.Error()
	}
	if err := update.Install(staged); err != nil {
		log.Println("update:", err)
		s.mu.Lock()
		s.staged = ""
		s.st.State = "error"
		s.st.Error = err.Error()
		s.mu.Unlock()
		return err.Error()
	}
	if err := update.Relaunch(self); err != nil {
		log.Println("update:", err)
		return trText(langOfSettings(s.Settings), "update.installedNoStart", err.Error())
	}
	go func() {
		time.Sleep(300 * time.Millisecond)
		os.Exit(0)
	}()
	return ""
}
