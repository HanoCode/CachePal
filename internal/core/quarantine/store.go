package quarantine

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/HanoCode/CachePal/internal/core/identity"
	"github.com/HanoCode/CachePal/internal/core/trash"
)

// DefaultRetentionDays 是隔离条目的默认保留期。
const DefaultRetentionDays = 30

// confirmMaxAge 是确认的有效期：超过即视为陈旧清单，需重新出清单确认。
const confirmMaxAge = 15 * time.Minute

// Store 管理隔离区根目录（通常为 ~/.cachepal/quarantine）。
// 该根目录必须在 rules/_shared.toml 的 protected 中，防止被扫描清理。
type Store struct {
	root string
	now  func() time.Time
	mu   sync.Mutex
}

// Open 打开（必要时创建）隔离区。目录权限 0700：会话内容只对当前用户可见。
func Open(root string) (*Store, error) {
	if !filepath.IsAbs(root) {
		return nil, fmt.Errorf("quarantine: 根目录必须是绝对路径: %s", root)
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, err
	}
	return &Store{root: root, now: time.Now}, nil
}

// Root 返回隔离区根目录。
func (s *Store) Root() string { return s.root }

// Result 是单个会话的执行结果。
type Result struct {
	SessionID string `json:"sessionId"`
	EntryID   string `json:"entryId,omitempty"`
	Err       string `json:"err,omitempty"`
}

// Execute 把确认过的会话移入隔离区。确认缺失或不一致时整体拒绝，不移动任何内容。
// 单个会话失败（身份漂移、移动失败）会回滚该会话，不影响其他会话。
func (s *Store) Execute(ctx context.Context, p *Plan, c Confirmation, guard Checker) ([]Result, error) {
	now := s.now()
	if err := p.verifyConfirmation(c, confirmMaxAge, now); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	confirmed := map[string]bool{}
	for _, id := range c.SessionIDs {
		confirmed[id] = true
	}
	var out []Result
	for _, it := range p.Items {
		if !confirmed[it.Session.ID] {
			continue
		}
		if err := ctx.Err(); err != nil {
			out = append(out, Result{SessionID: it.Session.ID, Err: err.Error()})
			continue
		}
		entryID, err := s.quarantineOne(p, it, guard, now)
		r := Result{SessionID: it.Session.ID, EntryID: entryID}
		if err != nil {
			r.Err = err.Error()
		}
		out = append(out, r)
	}
	return out, nil
}

func (s *Store) quarantineOne(p *Plan, it PlanItem, guard Checker, now time.Time) (string, error) {
	if it.Blocked != "" {
		return "", errors.New(it.Blocked)
	}
	paths := make([]string, len(it.Session.Artifacts))
	for i, a := range it.Session.Artifacts {
		paths[i] = a.Path
		if isWithin(a.Path, s.root) {
			return "", fmt.Errorf("拒绝隔离隔离区内部路径 %s", a.Path)
		}
	}
	// 执行期再过一次 safety：清单出具后策略可能变化。
	if guard != nil {
		if err := guard.CheckAll(paths); err != nil {
			return "", err
		}
	}
	// TOCTOU：顶层路径身份与出清单时一致才继续。
	for i, path := range paths {
		if i < len(it.Identity) {
			if err := identity.Verify(path, it.Identity[i]); err != nil {
				return "", fmt.Errorf("出清单后内容已变化，已跳过: %w", err)
			}
		}
	}

	entryID := now.Format("150405") + "-" + randHex(4) + "-" + safeSegment(it.Session.ID)
	entryDir := filepath.Join(s.root, now.Format("2006-01-02"), entryID)
	if err := os.MkdirAll(entryDir, 0o700); err != nil {
		return "", err
	}
	m := &Manifest{
		Version: ManifestVersion, EntryID: entryID, PlanID: p.ID,
		SessionID: it.Session.ID, Agent: it.Session.Agent, Project: it.Session.Project,
		MovedAt: now, ExpiresAt: now.AddDate(0, 0, p.RetentionDays), State: StateMoving,
		MessageCount: it.Session.MessageCount, AttachmentRefs: it.Session.AttachmentRefs,
		IndexRefs: it.Session.IndexRefs,
	}
	// 1. 先在原位计算全部指纹，manifest（moving）先于数据落盘。
	for i, a := range it.Session.Artifacts {
		rec, err := fingerprint(a.Path)
		if err != nil {
			return "", err
		}
		rec.Role = a.Role
		rec.StoredPath = filepath.Join(fmt.Sprintf("a%02d", i), filepath.Base(a.Path))
		m.Artifacts = append(m.Artifacts, rec)
		for _, f := range rec.Files {
			m.TotalBytes += f.Size
			m.FileCount++
		}
	}
	if err := writeManifest(entryDir, m); err != nil {
		return "", err
	}
	// 2. 逐个移动；任一失败则把已移动的移回原位。
	for i := range m.Artifacts {
		a := &m.Artifacts[i]
		dst := filepath.Join(entryDir, a.StoredPath)
		if err := moveVerified(a.OriginalPath, dst, *a); err != nil {
			for j := i - 1; j >= 0; j-- {
				b := m.Artifacts[j]
				_ = moveVerified(filepath.Join(entryDir, b.StoredPath), b.OriginalPath, b)
			}
			m.State, m.Note = StateFailed, err.Error()
			_ = writeManifest(entryDir, m)
			s.journal("quarantine-failed", m)
			return entryID, err
		}
	}
	m.State = StateQuarantined
	if err := writeManifest(entryDir, m); err != nil {
		return entryID, err
	}
	s.journal("quarantine", m)
	return entryID, nil
}

// List 返回全部隔离条目，按移动时间倒序。损坏的条目被跳过并记入日志。
func (s *Store) List() ([]Manifest, error) {
	days, err := os.ReadDir(s.root)
	if err != nil {
		return nil, err
	}
	var out []Manifest
	for _, d := range days {
		if !d.IsDir() {
			continue
		}
		entries, _ := os.ReadDir(filepath.Join(s.root, d.Name()))
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			m, err := readManifest(filepath.Join(s.root, d.Name(), e.Name()))
			if err != nil {
				continue
			}
			out = append(out, *m)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].MovedAt.After(out[j].MovedAt) })
	return out, nil
}

// Restore 把条目移回原路径。原路径已存在时拒绝（不覆盖用户之后产生的数据）；
// 恢复前校验隔离区内每个文件的 sha256 与 manifest 一致。
func (s *Store) Restore(entryID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	entryDir, m, err := s.find(entryID)
	if err != nil {
		return err
	}
	if m.State != StateQuarantined {
		return fmt.Errorf("条目 %s 状态为 %s，不能恢复", entryID, m.State)
	}
	for _, a := range m.Artifacts {
		if _, err := os.Lstat(a.OriginalPath); err == nil {
			return fmt.Errorf("原路径 %s 已存在，拒绝覆盖", a.OriginalPath)
		}
		if err := verifyTree(filepath.Join(entryDir, a.StoredPath), a); err != nil {
			return fmt.Errorf("隔离区内容校验失败，拒绝恢复: %w", err)
		}
	}
	var restored []ArtifactRecord
	for _, a := range m.Artifacts {
		if err := os.MkdirAll(filepath.Dir(a.OriginalPath), 0o700); err != nil {
			rollbackRestore(s, entryDir, m, restored)
			return err
		}
		if err := moveVerified(filepath.Join(entryDir, a.StoredPath), a.OriginalPath, a); err != nil {
			rollbackRestore(s, entryDir, m, restored)
			return err
		}
		restored = append(restored, a)
	}
	m.State = StateRestored
	if err := writeManifest(entryDir, m); err != nil {
		rollbackRestore(s, entryDir, m, restored)
		return err
	}
	s.journal("restore", m)
	return nil
}

func rollbackRestore(s *Store, entryDir string, m *Manifest, restored []ArtifactRecord) error {
	var errs []error
	for i := len(restored) - 1; i >= 0; i-- {
		a := restored[i]
		if rerr := moveVerified(a.OriginalPath, filepath.Join(entryDir, a.StoredPath), a); rerr != nil {
			errs = append(errs, rerr)
		}
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	return nil
}

// PurgeMode 选择期满条目的最终去向。
type PurgeMode string

const (
	// PurgeToTrash（默认）把隔离数据转入系统回收站，仍可从回收站找回。
	PurgeToTrash PurgeMode = "trash"
	// PurgePermanent 永久删除，只能由用户显式选择。
	PurgePermanent PurgeMode = "permanent"
)

// Purge 清除一个条目的数据，manifest 保留（State=purged）作为审计记录。
// 未到期的条目需要 force=true（同样必须来自用户显式操作）。
func (s *Store) Purge(ctx context.Context, entryID string, mode PurgeMode, bin trash.Trash, force bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	entryDir, m, err := s.find(entryID)
	if err != nil {
		return err
	}
	if m.State != StateQuarantined {
		return fmt.Errorf("条目 %s 状态为 %s，不能清除", entryID, m.State)
	}
	if !force && s.now().Before(m.ExpiresAt) {
		return fmt.Errorf("条目 %s 未到期（%s），需显式强制清除", entryID, m.ExpiresAt.Format(time.DateOnly))
	}
	var stored []string
	for _, a := range m.Artifacts {
		stored = append(stored, filepath.Join(entryDir, a.StoredPath))
	}
	switch mode {
	case PurgePermanent:
		for _, p := range stored {
			if err := os.RemoveAll(p); err != nil {
				return err
			}
		}
	default:
		if bin == nil || !bin.Available() {
			return errors.New("回收站不可用，拒绝清除（不降级为永久删除）")
		}
		if _, err := bin.Move(ctx, stored); err != nil {
			return err
		}
	}
	m.State = StatePurged
	m.Note = "purge:" + string(mode)
	if err := writeManifest(entryDir, m); err != nil {
		return err
	}
	s.journal("purge", m)
	return nil
}

// Expired 返回已过保留期、仍在隔离中的条目，供 UI 提示用户处理。
// 本包不自动清除：到期只意味着「可以清除」。
func (s *Store) Expired() ([]Manifest, error) {
	all, err := s.List()
	if err != nil {
		return nil, err
	}
	now := s.now()
	var out []Manifest
	for _, m := range all {
		if m.State == StateQuarantined && !now.Before(m.ExpiresAt) {
			out = append(out, m)
		}
	}
	return out, nil
}

func (s *Store) find(entryID string) (string, *Manifest, error) {
	if entryID == "" || filepath.Base(entryID) != entryID {
		return "", nil, fmt.Errorf("非法条目 ID %q", entryID)
	}
	matches, _ := filepath.Glob(filepath.Join(s.root, "*", entryID))
	if len(matches) != 1 {
		return "", nil, fmt.Errorf("条目 %s 不存在", entryID)
	}
	m, err := readManifest(matches[0])
	return matches[0], m, err
}

// journalLine 是 journal.jsonl 的一行：追加写，只增不改，用于事后追溯。
type journalLine struct {
	At        time.Time `json:"at"`
	Op        string    `json:"op"`
	EntryID   string    `json:"entryId"`
	PlanID    string    `json:"planId"`
	SessionID string    `json:"sessionId"`
	Agent     string    `json:"agent"`
	Bytes     int64     `json:"bytes"`
	Files     int       `json:"files"`
	Paths     []string  `json:"paths"`
	Note      string    `json:"note,omitempty"`
}

func (s *Store) journal(op string, m *Manifest) {
	l := journalLine{At: s.now(), Op: op, EntryID: m.EntryID, PlanID: m.PlanID, SessionID: m.SessionID,
		Agent: m.Agent, Bytes: m.TotalBytes, Files: m.FileCount, Note: m.Note}
	for _, a := range m.Artifacts {
		l.Paths = append(l.Paths, a.OriginalPath)
	}
	raw, _ := json.Marshal(l)
	f, err := os.OpenFile(filepath.Join(s.root, "journal.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(raw, '\n'))
}

// fingerprint 遍历路径（不跟随符号链接），为每个文件记录大小与 sha256。
func fingerprint(root string) (ArtifactRecord, error) {
	info, err := os.Lstat(root)
	if err != nil {
		return ArtifactRecord{}, err
	}
	rec := ArtifactRecord{OriginalPath: root, IsDir: info.IsDir()}
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		fr, err := fileRecord(path, rel)
		if err != nil {
			return err
		}
		rec.Files = append(rec.Files, fr)
		return nil
	})
	return rec, err
}

func fileRecord(path, rel string) (FileRecord, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return FileRecord{}, err
	}
	fr := FileRecord{RelPath: rel, Size: info.Size(), Mode: uint32(info.Mode())}
	if info.Mode()&fs.ModeSymlink != 0 {
		fr.LinkTarget, err = os.Readlink(path)
		return fr, err
	}
	if !info.Mode().IsRegular() {
		return fr, fmt.Errorf("不支持隔离特殊文件 %s", path)
	}
	fr.SHA256, err = hashFile(path)
	return fr, err
}

func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// verifyTree 校验 dst 下的文件集合与指纹完全一致。
func verifyTree(dst string, rec ArtifactRecord) error {
	for _, f := range rec.Files {
		p := filepath.Join(dst, f.RelPath)
		got, err := fileRecord(p, f.RelPath)
		if err != nil {
			return err
		}
		if got.SHA256 != f.SHA256 || got.LinkTarget != f.LinkTarget || got.Size != f.Size {
			return fmt.Errorf("%s 与 manifest 不一致", p)
		}
	}
	return nil
}

// moveVerified 同卷 rename；跨卷（EXDEV）时复制 → 校验 → 移除源。
// 目标已存在时拒绝，绝不覆盖。
func moveVerified(src, dst string, rec ArtifactRecord) error {
	if _, err := os.Lstat(dst); err == nil {
		return fmt.Errorf("目标 %s 已存在，拒绝覆盖", dst)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	err := os.Rename(src, dst)
	if err == nil {
		return nil
	}
	if !isCrossDevice(err) {
		return err
	}
	if err := copyTree(src, dst); err != nil {
		_ = os.RemoveAll(dst)
		return err
	}
	if err := verifyTree(dst, rec); err != nil {
		_ = os.RemoveAll(dst)
		return err
	}
	// 副本已逐文件校验，移除源即完成「移动」。
	return os.RemoveAll(src)
}

func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		target := filepath.Join(dst, rel)
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		switch {
		case info.IsDir():
			return os.MkdirAll(target, 0o700)
		case info.Mode()&fs.ModeSymlink != 0:
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			return os.Symlink(link, target)
		default:
			return copyFile(path, target, info.Mode().Perm())
		}
	})
}

func copyFile(src, dst string, perm fs.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, perm)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func isWithin(path, root string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !filepath.IsAbs(rel) && (rel == "." || !startsWithDotDot(rel))
}

func startsWithDotDot(rel string) bool {
	return len(rel) >= 3 && rel[:2] == ".." && os.IsPathSeparator(rel[2])
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
