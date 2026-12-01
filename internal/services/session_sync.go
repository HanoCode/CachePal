package services

import (
	"errors"
	"time"

	"github.com/HanoCode/CachePal/internal/core/sessionsync"
)

// SessionSyncDTO 是设置页同步区的配置快照。口令不回传明文，只回传是否已设置。
type SessionSyncDTO struct {
	Configured    bool   `json:"configured"`
	Target        string `json:"target"`
	PassphraseSet bool   `json:"passphraseSet"`
}

// SessionSyncStatusDTO 是同步状态页数据：配置 + 本机/远端会话概况。
type SessionSyncStatusDTO struct {
	SessionSyncDTO
	Local  sessionsync.LocalSummary  `json:"local"`
	Remote sessionsync.RemoteSummary `json:"remote"`
}

// SessionSyncPushDTO / SessionSyncPullDTO 是一次推送/拉取的结果。
type SessionSyncPushDTO struct {
	Pushed    []string `json:"pushed"`
	Skipped   []string `json:"skipped"`
	Conflicts []string `json:"conflicts"`
	Errors    []string `json:"errors"`
}

type SessionSyncPullDTO struct {
	Restored []string `json:"restored"`
	Skipped  []string `json:"skipped"`
	Errors   []string `json:"errors"`
}

// GetSessionSyncConfig 返回同步配置（口令只回是否已设置）。
func (t *TaskService) GetSessionSyncConfig() SessionSyncDTO {
	out := SessionSyncDTO{}
	c, err := sessionsync.LoadConfig()
	if err != nil {
		return out // 未配置：全零值
	}
	return SessionSyncDTO{Configured: true, Target: c.Target, PassphraseSet: c.Passphrase != ""}
}

// SaveSessionSyncConfig 写入同步目录与口令。passphrase 为空表示沿用已有口令；
// 首次配置必须提供口令。配置存于 ~/.cachepal/sync.json（0600），
// 不进 0644 的 settings.json——口令不得放宽权限。
func (t *TaskService) SaveSessionSyncConfig(target, passphrase string) error {
	c, err := sessionsync.LoadConfig()
	if err != nil {
		if !errors.Is(err, sessionsync.ErrNotConfigured) {
			return err
		}
		c = sessionsync.Config{}
	}
	if passphrase == "" {
		if c.Passphrase == "" {
			return errors.New("passphrase is required on first setup")
		}
		passphrase = c.Passphrase
	}
	return sessionsync.SaveConfig(sessionsync.Config{Target: target, Passphrase: passphrase})
}

// SessionSyncStatus 汇总配置与本机/远端会话概况，供同步区首屏展示。
func (t *TaskService) SessionSyncStatus() SessionSyncStatusDTO {
	out := SessionSyncStatusDTO{Local: sessionsync.LocalSummary{PerAgent: map[string]int{}}}
	out.Local = sessionsync.ReadLocalSummary(homeDir())
	c, err := sessionsync.LoadConfig()
	if err != nil {
		return out
	}
	out.Configured = true
	out.Target = c.Target
	out.PassphraseSet = true
	out.Remote = sessionsync.ReadRemoteSummary(c.Target)
	return out
}

// SessionSyncPush 把本机会话增量推送到同步目录。加密口令取自配置。
func (t *TaskService) SessionSyncPush() SessionSyncPushDTO {
	res := SessionSyncPushDTO{Pushed: []string{}, Skipped: []string{}, Conflicts: []string{}, Errors: []string{}}
	c, err := sessionsync.LoadConfig()
	if err != nil {
		res.Errors = append(res.Errors, err.Error())
		return res
	}
	r, err := sessionsync.Push(c.Target, c.Passphrase, homeDir(), time.Now())
	if err != nil {
		res.Errors = append(res.Errors, err.Error())
		return res
	}
	res.Pushed, res.Skipped, res.Conflicts, res.Errors = r.Pushed, r.Skipped, r.Conflicts, r.Errors
	return res
}

// SessionSyncPull 把同步目录上本机没有的会话拉回本机（只补缺，不覆盖）。
func (t *TaskService) SessionSyncPull() SessionSyncPullDTO {
	res := SessionSyncPullDTO{Restored: []string{}, Skipped: []string{}, Errors: []string{}}
	c, err := sessionsync.LoadConfig()
	if err != nil {
		res.Errors = append(res.Errors, err.Error())
		return res
	}
	r, err := sessionsync.Pull(c.Target, c.Passphrase, homeDir())
	if err != nil {
		res.Errors = append(res.Errors, err.Error())
		return res
	}
	res.Restored, res.Skipped, res.Errors = r.Restored, r.Skipped, r.Errors
	return res
}
