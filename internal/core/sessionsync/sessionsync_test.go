package sessionsync

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/HanoCode/CachePal/internal/core/quarantine"
	"github.com/HanoCode/CachePal/internal/core/sessions"
)

// makeClaudeSession 在 home 下构造一个最小 Claude 会话（transcript+todo）。
func makeClaudeSession(t *testing.T, home, id string, mod time.Time) sessions.Info {
	t.Helper()
	proj := filepath.Join(home, ".claude", "projects", "proj-a")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	tr := filepath.Join(proj, id+".jsonl")
	content := "{\"type\":\"user\",\"cwd\":\"/tmp/proj-a\"}\n{\"type\":\"assistant\"}\n"
	if err := os.WriteFile(tr, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	todos := filepath.Join(home, ".claude", "todos", id+"-1.json")
	if err := os.MkdirAll(filepath.Dir(todos), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(todos, []byte("[]"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{tr, todos} {
		if err := os.Chtimes(p, mod, mod); err != nil {
			t.Fatal(err)
		}
	}
	return sessions.Info{
		Session: quarantine.Session{
			ID: id, Agent: "claude", Project: "proj-a",
			Artifacts: []quarantine.Artifact{
				{Path: tr, Role: "transcript"},
				{Path: todos, Role: "sidecar"},
			},
			LastActive: mod,
		},
		TotalBytes: int64(len(content) + 2),
		ModTime:    mod,
		LastUsed:   mod,
	}
}

func TestCryptoRoundtrip(t *testing.T) {
	plain := bytes.Repeat([]byte("x"), 5<<20+1234) // 跨多个分块
	var sealed bytes.Buffer
	if err := Encrypt(&sealed, bytes.NewReader(plain), "口令-secret"); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := Decrypt(&out, bytes.NewReader(sealed.Bytes()), "口令-secret"); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(plain, out.Bytes()) {
		t.Fatal("roundtrip mismatch")
	}
	// 空明文。
	var s2, o2 bytes.Buffer
	if err := Encrypt(&s2, strings.NewReader(""), "p"); err != nil {
		t.Fatal(err)
	}
	if err := Decrypt(&o2, bytes.NewReader(s2.Bytes()), "p"); err != nil {
		t.Fatal(err)
	}
}

func TestCryptoWrongPassphrase(t *testing.T) {
	var sealed bytes.Buffer
	if err := Encrypt(&sealed, strings.NewReader("hello"), "right"); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := Decrypt(&out, bytes.NewReader(sealed.Bytes()), "wrong"); err != ErrWrongPassphrase {
		t.Fatalf("want ErrWrongPassphrase, got %v", err)
	}
}

func TestPushPullRoundtrip(t *testing.T) {
	homeA := t.TempDir()
	homeB := t.TempDir()
	target := t.TempDir()
	base := time.Now()
	mod := base.Add(-time.Hour)

	id := "0190aaaa-1111-7222-8333-444455556666"
	makeClaudeSession(t, homeA, id, mod)

	res, err := Push(target, "pass", homeA, base)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Pushed) != 1 || len(res.Errors) != 0 {
		t.Fatalf("push: %+v", res)
	}

	// B 设备：索引可见，包加密（目录里找不到原文）。
	sum := ReadRemoteSummary(target)
	if sum.Count != 1 || sum.PerAgent["claude"] != 1 {
		t.Fatalf("remote summary: %+v", sum)
	}
	raw, _ := os.ReadFile(filepath.Join(target, StoreName, "claude", id+PackExt))
	if bytes.Contains(raw, []byte("proj-a")) {
		t.Fatal("plaintext leaked into pack file")
	}

	// 拉回 B 设备并校验内容。
	pull, err := Pull(target, "pass", homeB)
	if err != nil {
		t.Fatal(err)
	}
	if len(pull.Restored) != 1 {
		t.Fatalf("pull: %+v", pull)
	}
	got, err := os.ReadFile(filepath.Join(homeB, ".claude", "projects", "proj-a", id+".jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	want, _ := os.ReadFile(filepath.Join(homeA, ".claude", "projects", "proj-a", id+".jsonl"))
	if !bytes.Equal(got, want) {
		t.Fatal("restored content mismatch")
	}

	// 重复推送：unchanged；重复拉取：exists。
	res2, _ := Push(target, "pass", homeA, base.Add(2*time.Second))
	if len(res2.Skipped) != 1 || res2.Skipped[0] != "claude/"+id+" (unchanged)" {
		t.Fatalf("re-push: %+v", res2)
	}
	pull2, _ := Pull(target, "pass", homeB)
	if len(pull2.Skipped) != 1 {
		t.Fatalf("re-pull: %+v", pull2)
	}
}

func TestPushSkipsActive(t *testing.T) {
	home := t.TempDir()
	target := t.TempDir()
	id := "0190bbbb-1111-7222-8333-444455556666"
	makeClaudeSession(t, home, id, time.Now())
	res, err := Push(target, "pass", home, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Skipped) != 1 || !strings.Contains(res.Skipped[0], "active") {
		t.Fatalf("want active skip: %+v", res)
	}
}

func TestPushConflictKeepsOldPack(t *testing.T) {
	homeA := t.TempDir()
	homeB := t.TempDir()
	target := t.TempDir()
	base := time.Now()
	old := base.Add(-2 * time.Hour)      // 会话初版
	t0 := base.Add(-1 * time.Hour)       // 首次推送（距初版 1h，不触发 active）
	newer := base.Add(-30 * time.Minute) // 会话更新版
	t1 := base.Add(-10 * time.Minute)    // 冲突推送（距更新版 20min）
	id := "0190cccc-1111-7222-8333-444455556666"

	makeClaudeSession(t, homeA, id, old)
	if res, err := Push(target, "pass", homeA, t0); err != nil || len(res.Pushed) != 1 {
		t.Fatalf("push1: %+v %v", res, err)
	}
	// B 拉回后，本地又改了同一会话（新 LastUsed）→ 冲突，旧包留档。
	makeClaudeSession(t, homeB, id, old)
	if _, err := Pull(target, "pass", homeB); err != nil {
		t.Fatal(err)
	}
	makeClaudeSession(t, homeB, id, newer)
	res, err := Push(target, "pass", homeB, t1)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Conflicts) != 1 || len(res.Pushed) != 1 {
		t.Fatalf("conflict push: %+v", res)
	}
	matches, _ := filepath.Glob(filepath.Join(target, StoreName, "claude", "*.conflict-*.cspack"))
	if len(matches) != 1 {
		t.Fatalf("conflict backup missing: %v", matches)
	}
}

func TestPullRejectsBadPackPath(t *testing.T) {
	home := t.TempDir()
	target := t.TempDir()
	m := &Manifest{SchemaVersion: 1, Sessions: []RemoteSession{{
		ID: "evil", Agent: "claude", File: "../evil.cspack",
	}}}
	if err := os.MkdirAll(storeDir(target), 0o700); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(m)
	if err := os.WriteFile(manifestPath(target), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := Pull(target, "pass", home)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Errors) != 1 || !strings.Contains(res.Errors[0], "bad pack path") {
		t.Fatalf("want bad pack path: %+v", res)
	}
}

func TestRestoreRejectsForbiddenMember(t *testing.T) {
	// 构造含越级成员的包：entry.json 合法但 tar 里有 ../../escape。
	var tarbuf bytes.Buffer
	tw := tar.NewWriter(&tarbuf)
	meta := []byte(`{"schemaVersion":1,"id":"x","agent":"claude","files":[{"path":".claude/projects/a/1.jsonl","role":"transcript"}]}`)
	_ = writeTarFile(tw, entryName, int64(len(meta)), func(w io.Writer) error { _, e := w.Write(meta); return e })
	_ = writeTarFile(tw, ".claude/projects/a/1.jsonl", 2, func(w io.Writer) error { _, e := w.Write([]byte("ok")); return e })
	_ = writeTarFile(tw, "../../escape.txt", 2, func(w io.Writer) error { _, e := w.Write([]byte("no")); return e })
	tw.Close()

	// 包成合法加密负载（gzip → 加密）。
	var gzbuf bytes.Buffer
	gz := gzip.NewWriter(&gzbuf)
	if _, err := gz.Write(tarbuf.Bytes()); err != nil {
		t.Fatal(err)
	}
	gz.Close()
	var sealed bytes.Buffer
	if err := Encrypt(&sealed, bytes.NewReader(gzbuf.Bytes()), "pass"); err != nil {
		t.Fatal(err)
	}
	pf := filepath.Join(t.TempDir(), "p.cspack")
	if err := os.WriteFile(pf, sealed.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(pf)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	tmpf, err := decryptTempFile(f, "pass", "")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { tmpf.Close(); os.Remove(tmpf.Name()) }()
	_, err = restoreSession(t.TempDir(), tmpf, true)
	if err == nil || !strings.Contains(err.Error(), "unexpected member") {
		t.Fatalf("want forbidden member rejection, got %v", err)
	}
}

func TestChecksumMismatchDetected(t *testing.T) {
	var sealed bytes.Buffer
	if err := Encrypt(&sealed, strings.NewReader("payload"), "pass"); err != nil {
		t.Fatal(err)
	}
	_, err := decryptTempFile(bytes.NewReader(sealed.Bytes()), "pass", "deadbeef")
	if err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("want checksum mismatch, got %v", err)
	}
}

func TestConfigRoundtrip(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // darwin: UserHomeDir 读 $HOME
	if err := SaveConfig(Config{Target: "/tmp/x", Passphrase: "p"}); err != nil {
		t.Fatal(err)
	}
	c, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if c.Target != "/tmp/x" || c.Passphrase != "p" {
		t.Fatalf("config: %+v", c)
	}
	if fi, err := os.Stat(filepath.Join(c.Target, StoreName)); err == nil && fi.IsDir() {
		t.Fatal("SaveConfig must not create target store")
	}
}
