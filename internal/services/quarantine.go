package services

import (
	"context"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/HanoCode/CachePal/internal/core/quarantine"
	"github.com/HanoCode/CachePal/internal/core/rule"
	"github.com/HanoCode/CachePal/internal/core/safety"
	"github.com/HanoCode/CachePal/internal/core/sessions"
	"github.com/HanoCode/CachePal/internal/core/trash"
)

// QuarantineService 把已有 core 隔离区接到 UI。
//
// 只做三件事：参数校验、组合 core、DTO 映射。风险判定、确认校验、sha256、
// 移动与回滚全部在 core/quarantine 内，本文件不重写任何安全规则。
//
// 会话是高价值不可再生数据：发现与聚合只读；移动必须经结构化清单 +
// digest 绑定确认；恢复前校验 sha256；清除默认进回收站，永久删除需显式选择。
type QuarantineService struct {
	ctx      context.Context
	Settings *SettingsService

	mu    sync.Mutex
	store *quarantine.Store
	bin   trash.Trash
	guard quarantine.Checker
	// plans 保存最近生成的清单，Execute 时必须能取回同一份（digest 绑定）。
	// 应用重启后内存清单丢失，调用方需重新 Prepare — 这正是确认过期语义。
	plans map[string]*quarantine.Plan
}

var _ interface {
	ServiceStartup(context.Context, application.ServiceOptions) error
} = (*QuarantineService)(nil)

// ServiceStartup 装配隔离区根目录、回收站后端与 safety 策略。
// 回收站不可用时 Store/List/Restore 仍可用，Purge 会整体拒绝。
func (s *QuarantineService) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	s.ctx = ctx
	home := homeDir()
	if home == "" {
		return fmt.Errorf("quarantine: 无法定位用户目录")
	}
	root := filepath.Join(home, ".cachepal", "quarantine")
	store, err := quarantine.Open(root)
	if err != nil {
		return fmt.Errorf("quarantine: 打开隔离区失败: %w", err)
	}
	s.store = store
	s.bin = trash.New()
	s.guard = newQuarantineChecker()
	s.plans = map[string]*quarantine.Plan{}
	return nil
}

// newQuarantineChecker 沿用内置规则的全局 protected 清单构造 safety 策略。
// 与 skills 删除底座同源：规则库加载失败时 fail-closed（空 protected + 基础红线）。
func newQuarantineChecker() quarantine.Checker {
	reg, err := rule.LoadBuiltin()
	if err != nil {
		return safety.NewPolicy(homeDir(), nil, nil, nil, false)
	}
	return safety.NewPolicy(homeDir(), reg.Protected, nil, nil, false)
}

func (s *QuarantineService) ready() error {
	if s.store == nil {
		return fmt.Errorf("隔离区尚未初始化")
	}
	return nil
}

// ---- DTO ----

// QuarantineSessionDTO 是展示给用户的单个会话（发现阶段，只读）。
type QuarantineSessionDTO struct {
	ID             string   `json:"id"`
	Agent          string   `json:"agent"`
	Project        string   `json:"project"`
	Title          string   `json:"title,omitempty"`
	MessageCount   int      `json:"messageCount"`
	AttachmentRefs int      `json:"attachmentRefs"`
	LastActive     string   `json:"lastActive"`
	TotalBytes     int64    `json:"totalBytes"`
	FileCount      int      `json:"fileCount"`
	Paths          []string `json:"paths"`
	IndexRefs      []string `json:"indexRefs,omitempty"`
}

// QuarantineGroupDTO 是会话聚合视图中的一行。
type QuarantineGroupDTO struct {
	GroupID         string `json:"groupId"`
	Agent           string `json:"agent"`
	ProjectPath     string `json:"projectPath"`
	SessionIDPrefix string `json:"sessionIdPrefix"`
	SessionCount    int    `json:"sessionCount"`
	FileCount       int    `json:"fileCount"`
	TotalBytes      int64  `json:"totalBytes"`
	LastAccessAt    string `json:"lastAccessAt"`
	Within7d        int    `json:"within7d"`
	D7To30          int    `json:"d7to30"`
	Over30d         int    `json:"over30d"`
	// SessionIDs 用于展开回精确会话；批量隔离先展开再逐个进确认清单。
	SessionIDs []string `json:"sessionIds"`
}

// QuarantinePreviewDTO 是会话发现 + 聚合的只读预览。
type QuarantinePreviewDTO struct {
	SchemaVersion int                    `json:"schemaVersion"`
	GeneratedAt   string                 `json:"generatedAt"`
	Platform      string                 `json:"platform"`
	Boundary      string                 `json:"boundary"`
	Disclaimer    string                 `json:"disclaimer"`
	Groups        []QuarantineGroupDTO   `json:"groups"`
	Sessions      []QuarantineSessionDTO `json:"sessions"`
}

// QuarantineItemDTO 是确认清单中的一行（一个会话）。
type QuarantineItemDTO struct {
	SessionID    string   `json:"sessionId"`
	Agent        string   `json:"agent"`
	Project      string   `json:"project"`
	Title        string   `json:"title,omitempty"`
	TotalBytes   int64    `json:"totalBytes"`
	FileCount    int      `json:"fileCount"`
	MessageCount int      `json:"messageCount"`
	Artifacts    []string `json:"artifacts"`
	IndexRefs    []string `json:"indexRefs,omitempty"`
	Blocked      string   `json:"blocked,omitempty"`
}

// QuarantinePlanDTO 是删除前必须展示的结构化清单。
type QuarantinePlanDTO struct {
	PlanID        string              `json:"planId"`
	CreatedAt     string              `json:"createdAt"`
	Digest        string              `json:"digest"`
	RetentionDays int                 `json:"retentionDays"`
	Boundary      string              `json:"boundary"`
	Items         []QuarantineItemDTO `json:"items"`
}

// QuarantineConfirmDTO 是用户对清单的显式确认。Execute 必须原样带回，
// core 会校验 PlanID / Digest / 勾选子集 / 15 分钟有效期。
type QuarantineConfirmDTO struct {
	PlanID      string   `json:"planId"`
	Digest      string   `json:"digest"`
	SessionIDs  []string `json:"sessionIds"`
	ConfirmedAt string   `json:"confirmedAt"`
}

// QuarantineResultDTO 是单个会话的执行结果。
type QuarantineResultDTO struct {
	SessionID string `json:"sessionId"`
	EntryID   string `json:"entryId,omitempty"`
	Err       string `json:"err,omitempty"`
}

// QuarantineExecuteDTO 汇总一次隔离执行。
type QuarantineExecuteDTO struct {
	Boundary string                `json:"boundary"`
	Results  []QuarantineResultDTO `json:"results"`
	Err      string                `json:"err,omitempty"`
}

// QuarantineEntryDTO 是隔离区中的一条台账。
type QuarantineEntryDTO struct {
	EntryID        string   `json:"entryId"`
	SessionID      string   `json:"sessionId"`
	Agent          string   `json:"agent"`
	Project        string   `json:"project"`
	State          string   `json:"state"`
	MovedAt        string   `json:"movedAt"`
	ExpiresAt      string   `json:"expiresAt"`
	MessageCount   int      `json:"messageCount"`
	AttachmentRefs int      `json:"attachmentRefs"`
	TotalBytes     int64    `json:"totalBytes"`
	FileCount      int      `json:"fileCount"`
	OriginalPaths  []string `json:"originalPaths"`
	Note           string   `json:"note,omitempty"`
	Expired        bool     `json:"expired"`
}

// QuarantineListDTO 是隔离区条目列表。
type QuarantineListDTO struct {
	Boundary string               `json:"boundary"`
	Root     string               `json:"root"`
	Entries  []QuarantineEntryDTO `json:"entries"`
	Err      string               `json:"err,omitempty"`
}

// QuarantineOpDTO 是 Restore / Purge 的结果。
type QuarantineOpDTO struct {
	OK  bool   `json:"ok"`
	Err string `json:"err,omitempty"`
}

// ---- 方法 ----

// Preview 只读发现会话并按 agent + 项目 + 会话 ID 前缀聚合。
// prefixLen=0 表示只按项目分组；>0 时把大项目切成固定桶（无语义）。
func (s *QuarantineService) Preview(prefixLen int) QuarantinePreviewDTO {
	out := QuarantinePreviewDTO{
		SchemaVersion: sessions.ViewSchemaVersion,
		GeneratedAt:   timeNow().Format(time.RFC3339),
		Platform:      runtime.GOOS,
		Boundary:      quarantine.BoundaryNotice,
		Disclaimer:    sessions.ViewDisclaimer,
		Groups:        []QuarantineGroupDTO{},
		Sessions:      []QuarantineSessionDTO{},
	}
	home := homeDir()
	if home == "" {
		return out
	}
	if prefixLen < 0 || prefixLen > 64 {
		prefixLen = 0
	}
	infos := sessions.Discover(home)
	view := sessions.Aggregate(infos, prefixLen, timeNow())
	for _, g := range view.Groups {
		out.Groups = append(out.Groups, QuarantineGroupDTO{
			GroupID: g.Key, Agent: g.Agent, ProjectPath: g.Project,
			SessionIDPrefix: g.IDPrefix, SessionCount: g.SessionCount,
			FileCount: g.FileCount, TotalBytes: g.TotalBytes,
			LastAccessAt: g.Newest.Format(time.RFC3339),
			Within7d:     g.Ages.Within7d, D7To30: g.Ages.D7To30, Over30d: g.Ages.Over30d,
			SessionIDs: append([]string(nil), g.SessionIDs...),
		})
	}
	for _, in := range infos {
		paths := make([]string, 0, len(in.Artifacts))
		for _, a := range in.Artifacts {
			paths = append(paths, a.Path)
		}
		out.Sessions = append(out.Sessions, QuarantineSessionDTO{
			ID: in.ID, Agent: in.Agent, Project: in.Project, Title: in.Title,
			MessageCount: in.MessageCount, AttachmentRefs: in.AttachmentRefs,
			LastActive: in.LastUsed.Format(time.RFC3339), TotalBytes: in.TotalBytes,
			FileCount: in.FileCount, Paths: paths, IndexRefs: append([]string(nil), in.IndexRefs...),
		})
	}
	return out
}

// Prepare 生成结构化清单（只读，不移动任何文件）。retentionDays<=0 时用默认值 30。
// 清单保存在服务内，Execute 必须能取回同一份；应用重启后需重新 Prepare。
func (s *QuarantineService) Prepare(retentionDays int) QuarantinePlanDTO {
	out := QuarantinePlanDTO{Items: []QuarantineItemDTO{}, Boundary: quarantine.BoundaryNotice}
	if err := s.ready(); err != nil {
		return out
	}
	if retentionDays <= 0 {
		retentionDays = quarantine.DefaultRetentionDays
	}
	if retentionDays > 365 {
		retentionDays = 365
	}
	home := homeDir()
	if home == "" {
		return out
	}
	var list []quarantine.Session
	for _, in := range sessions.Discover(home) {
		list = append(list, in.Session)
	}
	p := quarantine.BuildPlan(list, s.guard, retentionDays, timeNow())

	s.mu.Lock()
	s.plans[p.ID] = p
	s.mu.Unlock()

	out.PlanID = p.ID
	out.CreatedAt = p.CreatedAt.Format(time.RFC3339)
	out.Digest = p.Digest
	out.RetentionDays = p.RetentionDays
	for _, it := range p.Items {
		paths := make([]string, 0, len(it.Session.Artifacts))
		for _, a := range it.Session.Artifacts {
			paths = append(paths, a.Path)
		}
		out.Items = append(out.Items, QuarantineItemDTO{
			SessionID: it.Session.ID, Agent: it.Session.Agent, Project: it.Session.Project,
			Title: it.Session.Title, TotalBytes: it.TotalBytes, FileCount: it.FileCount,
			MessageCount: it.Session.MessageCount, Artifacts: paths,
			IndexRefs: append([]string(nil), it.Session.IndexRefs...), Blocked: it.Blocked,
		})
	}
	return out
}

// Confirm 把用户勾选的会话变成确认 token。空勾选被 core 拒绝。
func (s *QuarantineService) Confirm(planID string, sessionIDs []string) (QuarantineConfirmDTO, error) {
	var out QuarantineConfirmDTO
	if err := s.ready(); err != nil {
		return out, err
	}
	s.mu.Lock()
	p := s.plans[planID]
	s.mu.Unlock()
	if p == nil {
		return out, fmt.Errorf("清单 %s 不存在，请重新生成", planID)
	}
	if len(sessionIDs) == 0 {
		return out, fmt.Errorf("未选择任何会话")
	}
	c, err := p.Confirm(sessionIDs, timeNow())
	if err != nil {
		return out, err
	}
	return QuarantineConfirmDTO{
		PlanID: c.PlanID, Digest: c.Digest, SessionIDs: c.SessionIDs,
		ConfirmedAt: c.ConfirmedAt.Format(time.RFC3339Nano),
	}, nil
}

// Execute 只在有效确认下移动会话。确认缺失/过期/digest 不符时整体拒绝，不移动任何内容。
// 单个会话失败（身份漂移、移动失败）只回滚该会话，不影响其他会话。
func (s *QuarantineService) Execute(c QuarantineConfirmDTO) QuarantineExecuteDTO {
	out := QuarantineExecuteDTO{Boundary: quarantine.BoundaryNotice, Results: []QuarantineResultDTO{}}
	if err := s.ready(); err != nil {
		out.Err = err.Error()
		return out
	}
	if strings.TrimSpace(c.PlanID) == "" || strings.TrimSpace(c.Digest) == "" || len(c.SessionIDs) == 0 {
		out.Err = quarantine.ErrNotConfirmed.Error()
		return out
	}
	at, err := time.Parse(time.RFC3339Nano, c.ConfirmedAt)
	if err != nil {
		out.Err = quarantine.ErrNotConfirmed.Error()
		return out
	}
	s.mu.Lock()
	p := s.plans[c.PlanID]
	s.mu.Unlock()
	if p == nil {
		out.Err = "清单不存在或已过期，请重新生成"
		return out
	}
	core := quarantine.Confirmation{
		PlanID: c.PlanID, Digest: c.Digest, SessionIDs: c.SessionIDs, ConfirmedAt: at,
	}
	results, err := s.store.Execute(s.ctx, p, core, s.guard)
	if err != nil {
		out.Err = err.Error()
		return out
	}
	for _, r := range results {
		out.Results = append(out.Results, QuarantineResultDTO{
			SessionID: r.SessionID, EntryID: r.EntryID, Err: r.Err,
		})
	}
	return out
}

// List 返回隔离区全部条目（含已恢复/已清除的审计记录）。
func (s *QuarantineService) List() QuarantineListDTO {
	out := QuarantineListDTO{Boundary: quarantine.BoundaryNotice, Entries: []QuarantineEntryDTO{}}
	if err := s.ready(); err != nil {
		out.Err = err.Error()
		return out
	}
	out.Root = s.store.Root()
	all, err := s.store.List()
	if err != nil {
		out.Err = err.Error()
		return out
	}
	expired, _ := s.store.Expired()
	expiredSet := map[string]bool{}
	for _, m := range expired {
		expiredSet[m.EntryID] = true
	}
	now := timeNow()
	for _, m := range all {
		paths := make([]string, 0, len(m.Artifacts))
		for _, a := range m.Artifacts {
			paths = append(paths, a.OriginalPath)
		}
		out.Entries = append(out.Entries, QuarantineEntryDTO{
			EntryID: m.EntryID, SessionID: m.SessionID, Agent: m.Agent, Project: m.Project,
			State: string(m.State), MovedAt: m.MovedAt.Format(time.RFC3339),
			ExpiresAt: m.ExpiresAt.Format(time.RFC3339), MessageCount: m.MessageCount,
			AttachmentRefs: m.AttachmentRefs, TotalBytes: m.TotalBytes, FileCount: m.FileCount,
			OriginalPaths: paths, Note: m.Note,
			Expired: expiredSet[m.EntryID] || (m.State == quarantine.StateQuarantined && !now.Before(m.ExpiresAt)),
		})
	}
	return out
}

// Restore 把条目移回原路径。core 在恢复前逐文件校验 sha256；
// 原路径已存在时拒绝覆盖，不静默合并用户后续写入的数据。
func (s *QuarantineService) Restore(entryID string) QuarantineOpDTO {
	if err := s.ready(); err != nil {
		return QuarantineOpDTO{Err: err.Error()}
	}
	if entryID == "" || filepath.Base(entryID) != entryID {
		return QuarantineOpDTO{Err: "非法条目 ID"}
	}
	if err := s.store.Restore(entryID); err != nil {
		return QuarantineOpDTO{Err: err.Error()}
	}
	return QuarantineOpDTO{OK: true}
}

// Purge 清除一个条目。mode 只接受 "trash"（默认）或 "permanent"；
// permanent 必须 permanentConfirm=true（用户显式二次确认）+ force=true（未到期时强制执行）。
// 回收站不可用时 core 整体拒绝，绝不降级为永久删除。
func (s *QuarantineService) Purge(entryID, mode string, permanentConfirm, force bool) QuarantineOpDTO {
	if err := s.ready(); err != nil {
		return QuarantineOpDTO{Err: err.Error()}
	}
	if entryID == "" || filepath.Base(entryID) != entryID {
		return QuarantineOpDTO{Err: "非法条目 ID"}
	}
	var pm quarantine.PurgeMode
	switch mode {
	case "permanent":
		if !permanentConfirm {
			return QuarantineOpDTO{Err: "永久清除需要显式确认"}
		}
		pm = quarantine.PurgePermanent
	case "trash", "":
		pm = quarantine.PurgeToTrash
	default:
		return QuarantineOpDTO{Err: "未知的清除方式: " + mode}
	}
	if err := s.store.Purge(s.ctx, entryID, pm, s.bin, force); err != nil {
		return QuarantineOpDTO{Err: err.Error()}
	}
	return QuarantineOpDTO{OK: true}
}
