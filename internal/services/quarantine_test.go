package services

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/HanoCode/CachePal/internal/core/quarantine"
	"github.com/HanoCode/CachePal/internal/core/trash"
)

// qFakeTrash 是可注入的回收站后端，用于验证 Purge 的 trash-first 闸门。
type qFakeTrash struct{ available bool }

func (qFakeTrash) Name() string      { return "q-fake" }
func (f qFakeTrash) Available() bool { return f.available }
func (qFakeTrash) Move(_ context.Context, _ []string) ([]trash.Entry, error) {
	return nil, nil
}

// newTestQuarantine 构造一个落到临时目录的隔离区 service，避免碰真实 ~/.cachepal。
func newTestQuarantine(t *testing.T, bin trash.Trash) (*QuarantineService, string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "quarantine")
	store, err := quarantine.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	return &QuarantineService{
		ctx:   context.Background(),
		store: store,
		bin:   bin,
		plans: map[string]*quarantine.Plan{},
	}, root
}

// makeSession 在 dir 下造一个最小会话（顶层 transcript + sidecar 目录）。
func makeSession(t *testing.T, dir, id string) quarantine.Session {
	t.Helper()
	tr := filepath.Join(dir, id+".jsonl")
	if err := os.WriteFile(tr, []byte("line1\nline2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	side := filepath.Join(dir, id)
	if err := os.MkdirAll(side, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(side, "meta.json"), []byte(`{"t":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	return quarantine.Session{
		ID: id, Agent: "claude", Project: "proj", MessageCount: 2,
		Artifacts: []quarantine.Artifact{
			{Path: tr, Role: "transcript"},
			{Path: side, Role: "sidecar"},
		},
	}
}

// prepareInto 构造清单并塞进 service 的 plan 缓存（等价于 Prepare，但用测试会话）。
func prepareInto(t *testing.T, s *QuarantineService, sessions ...quarantine.Session) *quarantine.Plan {
	t.Helper()
	p := quarantine.BuildPlan(sessions, nil, 30, time.Now())
	s.plans[p.ID] = p
	return p
}

func TestQuarantineConfirmRejectsEmptyAndOutside(t *testing.T) {
	s, _ := newTestQuarantine(t, qFakeTrash{available: true})
	dir := t.TempDir()
	p := prepareInto(t, s, makeSession(t, dir, "s1"))

	if _, err := s.Confirm(p.ID, nil); err == nil {
		t.Fatal("空勾选应被拒绝")
	}
	if _, err := s.Confirm(p.ID, []string{"not-in-plan"}); err == nil {
		t.Fatal("清单外会话应被拒绝")
	}
	c, err := s.Confirm(p.ID, []string{"s1"})
	if err != nil {
		t.Fatal(err)
	}
	if c.PlanID != p.ID || c.Digest != p.Digest {
		t.Fatal("确认 token 未绑定清单 digest")
	}
}

func TestQuarantineExecuteRequiresValidConfirmation(t *testing.T) {
	s, _ := newTestQuarantine(t, qFakeTrash{available: true})
	dir := t.TempDir()
	sess := makeSession(t, dir, "s1")
	p := prepareInto(t, s, sess)
	c, _ := s.Confirm(p.ID, []string{"s1"})

	// digest 不匹配：整体拒绝，源文件仍在。
	bad := c
	bad.Digest = "deadbeef"
	out := s.Execute(bad)
	if out.Err == "" {
		t.Fatal("digest 不匹配的确认应被拒绝")
	}
	if _, err := os.Stat(sess.Artifacts[0].Path); err != nil {
		t.Fatal("拒绝执行后源文件不应被移动")
	}

	// 过期确认：整体拒绝。
	stale := c
	stale.ConfirmedAt = time.Now().Add(-time.Hour).Format(time.RFC3339Nano)
	out = s.Execute(stale)
	if out.Err == "" {
		t.Fatal("过期确认应被拒绝")
	}

	// 清单不存在：拒绝。
	out = s.Execute(QuarantineConfirmDTO{PlanID: "missing", Digest: c.Digest, SessionIDs: []string{"s1"}, ConfirmedAt: c.ConfirmedAt})
	if out.Err == "" {
		t.Fatal("不存在的清单应被拒绝")
	}
}

func TestQuarantineRoundTripMoveListRestore(t *testing.T) {
	s, _ := newTestQuarantine(t, qFakeTrash{available: true})
	dir := t.TempDir()
	sess := makeSession(t, dir, "s-round")
	p := prepareInto(t, s, sess)
	c, _ := s.Confirm(p.ID, []string{sess.ID})

	out := s.Execute(c)
	if out.Err != "" {
		t.Fatalf("Execute: %s", out.Err)
	}
	if len(out.Results) != 1 || out.Results[0].Err != "" || out.Results[0].EntryID == "" {
		t.Fatalf("执行结果异常: %+v", out.Results)
	}
	// 成功后原路径必须不存在。
	for _, a := range sess.Artifacts {
		if _, err := os.Lstat(a.Path); err == nil {
			t.Fatalf("隔离成功后原路径仍存在: %s", a.Path)
		}
	}

	list := s.List()
	if list.Err != "" || len(list.Entries) != 1 || list.Entries[0].State != string(quarantine.StateQuarantined) {
		t.Fatalf("List 异常: %+v", list)
	}
	entry := list.Entries[0]
	if len(entry.OriginalPaths) != 2 || entry.TotalBytes <= 0 {
		t.Fatalf("manifest 字段不完整: %+v", entry)
	}

	// restore：core 校验 sha256 后移回原位。
	if op := s.Restore(entry.EntryID); !op.OK {
		t.Fatalf("Restore: %s", op.Err)
	}
	for _, a := range sess.Artifacts {
		if _, err := os.Lstat(a.Path); err != nil {
			t.Fatalf("恢复后原路径缺失: %s", a.Path)
		}
	}
	body, _ := os.ReadFile(sess.Artifacts[0].Path)
	if string(body) != "line1\nline2\n" {
		t.Fatalf("恢复内容不一致: %q", body)
	}
}

func TestQuarantineRestoreRejectsTamperedContent(t *testing.T) {
	s, _ := newTestQuarantine(t, qFakeTrash{available: true})
	dir := t.TempDir()
	sess := makeSession(t, dir, "s-tamper")
	p := prepareInto(t, s, sess)
	c, _ := s.Confirm(p.ID, []string{sess.ID})
	out := s.Execute(c)
	if out.Err != "" || len(out.Results) != 1 || out.Results[0].Err != "" {
		t.Fatalf("Execute: %+v %s", out.Results, out.Err)
	}

	// 篡改隔离区内的文件，restore 前 hash 校验必须拦截。
	stored, err := filepath.Glob(filepath.Join(s.store.Root(), "*", out.Results[0].EntryID, "a00", "*.jsonl"))
	if err != nil || len(stored) != 1 {
		t.Fatalf("找不到隔离文件: %v %v", stored, err)
	}
	if err := os.WriteFile(stored[0], []byte("tampered"), 0o600); err != nil {
		t.Fatal(err)
	}
	if op := s.Restore(out.Results[0].EntryID); op.OK {
		t.Fatal("内容被篡改后 Restore 应被拒绝")
	}
	if _, err := os.Lstat(sess.Artifacts[0].Path); err == nil {
		t.Fatal("校验失败时不应把篡改内容恢复到原路径")
	}
}

func TestQuarantinePurgeGates(t *testing.T) {
	s, _ := newTestQuarantine(t, qFakeTrash{available: false})
	dir := t.TempDir()
	sess := makeSession(t, dir, "s-purge")
	p := prepareInto(t, s, sess)
	c, _ := s.Confirm(p.ID, []string{sess.ID})
	out := s.Execute(c)
	entry := out.Results[0].EntryID

	// 回收站不可用：trash 模式整体拒绝，不降级为永久删除。
	if op := s.Purge(entry, "trash", false, true); op.OK {
		t.Fatal("回收站不可用时 Purge 应拒绝")
	}
	// 永久删除无显式确认：拒绝。
	if op := s.Purge(entry, "permanent", false, true); op.OK {
		t.Fatal("永久删除缺少显式确认应拒绝")
	}
	// 未知模式：拒绝。
	if op := s.Purge(entry, "what", true, true); op.OK {
		t.Fatal("未知清除模式应拒绝")
	}
	// 显式确认永久删除：成功（临时目录，不碰真实数据）。
	if op := s.Purge(entry, "permanent", true, true); !op.OK {
		t.Fatalf("显式永久删除: %s", op.Err)
	}
	if got := s.List().Entries[0].State; got != string(quarantine.StatePurged) {
		t.Fatalf("清除后状态应为 purged，实际 %s", got)
	}
}
