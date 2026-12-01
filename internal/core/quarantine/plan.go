package quarantine

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/HanoCode/CachePal/internal/core/identity"
)

// Artifact 是一个会话拥有的一个顶层路径。Role 说明它是什么，供清单展示：
//   - transcript   对话记录（如 ~/.claude/projects/<proj>/<id>.jsonl）
//   - sidecar      会话专属附属目录（同名目录、session-env/<id>、file-history/<id>）
//   - summary      本地上下文摘要 / compact 结果
//   - attachment   会话私有附件副本（仅当确认只被该会话引用时才纳入）
//   - embedding    会话专属向量/索引分片（仅当按会话分片存储时才纳入）
type Artifact struct {
	Path string `json:"path"`
	Role string `json:"role"`
}

// Session 是一个待隔离的 AI 会话，由 agent 适配器（会话发现层）产出。
// 跨会话共享的数据（全局 SQLite、共享 embeddings 库、用户原始附件）不得出现在
// Artifacts 里，只能以 IndexRefs 形式列出并在清单中注明「不移动」。
type Session struct {
	ID             string     `json:"id"`
	Agent          string     `json:"agent"`
	Project        string     `json:"project"`
	Title          string     `json:"title,omitempty"`
	Artifacts      []Artifact `json:"artifacts"`
	MessageCount   int        `json:"messageCount"`
	AttachmentRefs int        `json:"attachmentRefs"`
	IndexRefs      []string   `json:"indexRefs,omitempty"`
	LastActive     time.Time  `json:"lastActive"`
}

// PlanItem 是结构化清单中的一行：一个会话及其将被移动的全部内容。
type PlanItem struct {
	Session    Session `json:"session"`
	TotalBytes int64   `json:"totalBytes"`
	FileCount  int     `json:"fileCount"`
	// Identity 是顶层路径在出清单时的身份快照，Execute 前复检（TOCTOU）。
	Identity []identity.FileIdentity `json:"-"`
	// Blocked 非空表示该会话不可隔离（被 safety 拒绝、路径缺失等），原因供展示。
	Blocked string `json:"blocked,omitempty"`
}

// Plan 是删除前必须展示给用户的结构化清单。Digest 绑定清单内容：
// 用户确认的是这一份清单，任何变化都会让确认失效。
type Plan struct {
	ID        string     `json:"id"`
	CreatedAt time.Time  `json:"createdAt"`
	Items     []PlanItem `json:"items"`
	// RetentionDays 是本次隔离的保留期，随清单一起确认。
	RetentionDays int    `json:"retentionDays"`
	Boundary      string `json:"boundary"`
	Digest        string `json:"digest"`
}

// Confirmation 是用户对某份 Plan 的显式确认。SessionIDs 是用户最终勾选的
// 子集（可以少于 Plan，不能多于 Plan）。
type Confirmation struct {
	PlanID      string    `json:"planId"`
	Digest      string    `json:"digest"`
	SessionIDs  []string  `json:"sessionIds"`
	ConfirmedAt time.Time `json:"confirmedAt"`
}

// ErrNotConfirmed 表示确认缺失、过期或与清单不符。
var ErrNotConfirmed = errors.New("quarantine: 清单未确认或确认与清单不一致")

// Checker 是 safety.Policy 的最小子集，便于测试注入。
type Checker interface {
	CheckAll(paths []string) error
}

// BuildPlan 生成结构化清单，只读：stat 与计数，不计算 sha256（sha256 在移动时
// 计算并写入 manifest，避免出清单阶段读完全部会话内容）。
func BuildPlan(sessions []Session, guard Checker, retentionDays int, now time.Time) *Plan {
	p := &Plan{
		ID:            "qp-" + strconv.FormatInt(now.UnixNano(), 36),
		CreatedAt:     now,
		RetentionDays: retentionDays,
		Boundary:      BoundaryNotice,
	}
	for _, s := range sessions {
		item := PlanItem{Session: s}
		paths := make([]string, 0, len(s.Artifacts))
		for _, a := range s.Artifacts {
			paths = append(paths, a.Path)
		}
		switch {
		case s.ID == "" || len(paths) == 0:
			item.Blocked = "会话缺少 ID 或没有可移动的内容"
		case guard != nil && guard.CheckAll(paths) != nil:
			item.Blocked = guard.CheckAll(paths).Error()
		default:
			for _, path := range paths {
				n, b, err := measure(path)
				if err != nil {
					item.Blocked = fmt.Sprintf("无法读取 %s: %v", path, err)
					break
				}
				item.FileCount += n
				item.TotalBytes += b
				item.Identity = append(item.Identity, identity.Capture(path))
			}
		}
		p.Items = append(p.Items, item)
	}
	p.Digest = planDigest(p)
	return p
}

// Confirm 用用户勾选的会话构造确认。勾选了清单外或被阻断的会话返回错误。
func (p *Plan) Confirm(sessionIDs []string, at time.Time) (Confirmation, error) {
	allowed := map[string]bool{}
	for _, it := range p.Items {
		if it.Blocked == "" {
			allowed[it.Session.ID] = true
		}
	}
	for _, id := range sessionIDs {
		if !allowed[id] {
			return Confirmation{}, fmt.Errorf("会话 %s 不在清单中或不可隔离", id)
		}
	}
	return Confirmation{PlanID: p.ID, Digest: p.Digest, SessionIDs: sessionIDs, ConfirmedAt: at}, nil
}

// verifyConfirmation 在 Execute 入口强制确认先于移动发生。
func (p *Plan) verifyConfirmation(c Confirmation, maxAge time.Duration, now time.Time) error {
	if c.PlanID != p.ID || c.Digest != p.Digest || planDigest(p) != p.Digest {
		return ErrNotConfirmed
	}
	if c.ConfirmedAt.IsZero() || c.ConfirmedAt.Before(p.CreatedAt) || now.Sub(c.ConfirmedAt) > maxAge {
		return ErrNotConfirmed
	}
	if len(c.SessionIDs) == 0 {
		return ErrNotConfirmed
	}
	return nil
}

// planDigest 对清单的可见内容做 sha256：会话 ID、每个路径、文件数与大小。
func planDigest(p *Plan) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s|%d\n", p.ID, p.RetentionDays)
	items := append([]PlanItem(nil), p.Items...)
	sort.Slice(items, func(i, j int) bool { return items[i].Session.ID < items[j].Session.ID })
	for _, it := range items {
		fmt.Fprintf(h, "%s|%s|%d|%d|%s\n", it.Session.ID, it.Session.Agent, it.FileCount, it.TotalBytes, it.Blocked)
		for _, a := range it.Session.Artifacts {
			fmt.Fprintf(h, "  %s|%s\n", a.Role, a.Path)
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// measure 统计路径下的文件数与逻辑大小，不跟随符号链接。
func measure(root string) (int, int64, error) {
	if _, err := os.Lstat(root); err != nil {
		return 0, 0, err
	}
	var n int
	var b int64
	err := filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		n++
		if info, ierr := d.Info(); ierr == nil && info.Mode().IsRegular() {
			b += info.Size()
		}
		return nil
	})
	return n, b, err
}

// safeSegment 把会话 ID 变成可作为目录名的片段。
func safeSegment(s string) string {
	var sb strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			sb.WriteRune(r)
		default:
			sb.WriteRune('_')
		}
	}
	out := sb.String()
	if len(out) > 64 {
		out = out[:64]
	}
	if out == "" {
		out = "session"
	}
	return out
}
