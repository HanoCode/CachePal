package services

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// remoteRuleStore 是一个可编排的规则商店：清单、规则包都由测试现场生成。
type remoteRuleStore struct {
	t       *testing.T
	srv     *httptest.Server
	packs   map[string][]byte // id -> zip 字节
	catalog RuleCatalog
	// signed 非 nil 时在发送前对当前清单签名（因此先改清单、后请求即可）。
	signed  ed25519.PrivateKey
	signErr bool // 为真时不签名，模拟被篡改的清单
}

func newRemoteRuleStore(t *testing.T) *remoteRuleStore {
	t.Helper()
	rs := &remoteRuleStore{t: t, packs: map[string][]byte{}, catalog: RuleCatalog{Version: 1}}
	rs.srv = httptest.NewServer(http.HandlerFunc(rs.serve))
	t.Cleanup(rs.srv.Close)
	return rs
}

func (rs *remoteRuleStore) serve(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == "/registry.json":
		body, _ := json.Marshal(rs.catalog)
		if rs.signed != nil && !rs.signErr {
			body = signCatalogForTest(rs.catalog, rs.signed)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	case strings.HasPrefix(r.URL.Path, "/packs/"):
		id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/packs/"), ".zip")
		body, ok := rs.packs[id]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(body)
	default:
		http.NotFound(w, r)
	}
}

// addPack 生成一个规则包并写入清单条目。extra 用于覆盖条目字段。
func (rs *remoteRuleStore) addPack(id, version, toml string, extra func(*RuleCatalogEntry)) {
	rs.t.Helper()
	body := makeTestPack(rs.t, id, version, toml)
	rs.packs[id] = body
	sum := sha256.Sum256(body)
	entry := RuleCatalogEntry{
		ID: id, Name: "Pack " + id, Version: version, Description: "test pack",
		URL: rs.srv.URL + "/packs/" + id + ".zip", SHA256: hex.EncodeToString(sum[:]),
		RuleCount: 1, Verified: true,
	}
	if extra != nil {
		extra(&entry)
	}
	rs.catalog.Packs = append(rs.catalog.Packs, entry)
}

func makeTestPack(t *testing.T, id, version, toml string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range map[string]string{
		"manifest.json":   testManifest(id, version),
		"rules/test.toml": toml,
	} {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func signCatalogForTest(cat RuleCatalog, key ed25519.PrivateKey) []byte {
	cat.Signature = nil
	raw, _ := json.Marshal(cat)
	sig := ed25519.Sign(key, raw)
	var back RuleCatalog
	_ = json.Unmarshal(raw, &back)
	back.Signature = &RuleCatalogSignature{
		Alg: "ed25519",
		Key: signingKeyFingerprint(key.Public().(ed25519.PublicKey)),
		Sig: base64.StdEncoding.EncodeToString(sig),
	}
	out, _ := json.Marshal(back)
	return out
}

// stWithRuleStoreURL 返回一个不落盘的设置快照，只关心清单地址。
func stWithRuleStoreURL(url string) *SettingsService {
	st := &SettingsService{}
	settings := st.DefaultSettings()
	settings.RuleStoreURL = url
	st.mu.Lock()
	st.snapshot = &settings
	st.mu.Unlock()
	return st
}

func TestRulePackRemoteInstallVerifiesSHAAndID(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	rs := newRemoteRuleStore(t)
	rs.addPack("pack-remote", "1.0.0", testPackRuleTOML, nil)
	s := &RuleStoreService{Settings: stWithRuleStoreURL(rs.srv.URL + "/registry.json")}
	old := ruleStoreDevMode
	ruleStoreDevMode = "1"
	t.Cleanup(func() { ruleStoreDevMode = old })

	if msg := s.DownloadAndInstallRulePack("pack-remote"); msg != "" {
		t.Fatalf("install: %s", msg)
	}
	led := readRulePackLedger()
	p, ok := findInstalledRulePack(led, "pack-remote")
	if !ok || !p.Enabled || !p.Verified || p.Source != "remote" {
		t.Fatalf("ledger: %+v ok=%v", p, ok)
	}
	reg, warnings := enabledPackRegistry()
	if len(warnings) != 0 || reg.FindRule("pack-test-cache") == nil {
		t.Fatalf("pack registry: warnings=%v", warnings)
	}

	// 清单条目指向的包里是另一个 ID：必须拒绝，否则台账会出现清单外的包。
	rs.packs["pack-remote"] = makeTestPack(t, "other-id", "1.1.0", testPackRuleTOML)
	rs.catalog.Packs[0].Version = "1.1.0"
	sum := sha256.Sum256(rs.packs["pack-remote"])
	rs.catalog.Packs[0].SHA256 = hex.EncodeToString(sum[:])
	// 强制刷新让新清单覆盖 6 小时缓存。
	if _, err := s.RefreshRemotePacks(); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	msg := s.DownloadAndInstallRulePack("pack-remote")
	if !strings.Contains(msg, "不一致") {
		t.Fatalf("id mismatch should be rejected, got %q", msg)
	}
}

func TestRulePackRemoteRejectsMissingOrBadSHA(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	rs := newRemoteRuleStore(t)
	rs.addPack("pack-nosum", "1.0.0", testPackRuleTOML, func(e *RuleCatalogEntry) { e.SHA256 = "" })
	rs.addPack("pack-badsum", "1.0.0", testPackRuleTOML, func(e *RuleCatalogEntry) {
		e.SHA256 = strings.Repeat("0", 64)
	})
	s := &RuleStoreService{Settings: stWithRuleStoreURL(rs.srv.URL + "/registry.json")}
	old := ruleStoreDevMode
	ruleStoreDevMode = "1"
	t.Cleanup(func() { ruleStoreDevMode = old })

	// 清单里 sha256 缺失时，界面也会把该包标为不可安装，所以直接调用安装会先被兜底。
	// 这里只断言不会写入任何包。
	for _, id := range []string{"pack-nosum", "pack-badsum"} {
		if msg := s.DownloadAndInstallRulePack(id); msg == "" {
			t.Fatalf("%s should be rejected", id)
		}
	}
	if len(readRulePackLedger().Packs) != 0 {
		t.Fatal("no pack should be installed")
	}
}

func TestRulePackPlatformMinVersionAndRevoked(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	rs := newRemoteRuleStore(t)
	rs.addPack("pack-future", "1.0.0", testPackRuleTOML, func(e *RuleCatalogEntry) { e.MinAppVersion = "99.0.0" })
	rs.addPack("pack-other-os", "1.0.0", testPackRuleTOML, func(e *RuleCatalogEntry) { e.Platforms = []string{"plan9"} })
	rs.addPack("pack-revoked", "1.0.0", testPackRuleTOML, nil)
	rs.catalog.Revoked = []string{"pack-revoked"}
	s := &RuleStoreService{Settings: stWithRuleStoreURL(rs.srv.URL + "/registry.json")}
	old := ruleStoreDevMode
	ruleStoreDevMode = "1"
	oldVer := ruleStoreAppVersion
	ruleStoreAppVersion = func() string { return "1.0.0" }
	t.Cleanup(func() { ruleStoreDevMode = old; ruleStoreAppVersion = oldVer })

	packs, err := s.RefreshRemotePacks()
	if err != nil {
		t.Fatalf("refresh: %v", err)
	}
	blocked := map[string]string{}
	for _, p := range packs {
		blocked[p.ID] = p.Blocked
	}
	if !strings.Contains(blocked["pack-future"], "99.0.0") {
		t.Fatalf("minAppVersion not enforced: %q", blocked["pack-future"])
	}
	if !strings.Contains(blocked["pack-other-os"], "不适用") {
		t.Fatalf("platform not enforced: %q", blocked["pack-other-os"])
	}
	if !strings.Contains(blocked["pack-revoked"], "撤回") {
		t.Fatalf("revoked not reported: %q", blocked["pack-revoked"])
	}
	if msg := s.DownloadAndInstallRulePack("pack-revoked"); !strings.Contains(msg, "撤回") {
		t.Fatalf("revoked install should fail, got %q", msg)
	}
}

func TestRuleCatalogSignature(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	oldKey := defaultRuleStorePublicKey
	defaultRuleStorePublicKey = base64.StdEncoding.EncodeToString(pub)
	t.Cleanup(func() { defaultRuleStorePublicKey = oldKey })

	cat := RuleCatalog{Version: 1, GeneratedAt: "2026-12-03T00:00:00Z", Packs: []RuleCatalogEntry{
		{ID: "a-pack", Name: "A", Version: "1.0.0", URL: "https://example.com/a.zip", SHA256: strings.Repeat("a", 64)},
	}}
	signed := signCatalogForTest(cat, priv)
	if err := verifyCatalogSignature(signed, nil); err != nil {
		t.Fatalf("valid signature rejected: %v", err)
	}

	// 篡改 sha256 而不重新签名：必须失败。
	var tampered RuleCatalog
	_ = json.Unmarshal(signed, &tampered)
	tampered.Packs[0].SHA256 = strings.Repeat("b", 64)
	raw, _ := json.Marshal(tampered)
	if err := verifyCatalogSignature(raw, nil); err == nil {
		t.Fatal("tampered catalog should fail verification")
	}

	// 公钥钉住后，缺签名的清单也被拒绝。
	unsigned, _ := json.Marshal(cat)
	if err := verifyCatalogSignature(unsigned, nil); err == nil {
		t.Fatal("unsigned catalog should be rejected when key is pinned")
	}

	// 公钥未钉住时（社区构建），无签名清单照常可用。
	defaultRuleStorePublicKey = ""
	if err := verifyCatalogSignature(unsigned, nil); err != nil {
		t.Fatalf("unsigned catalog should be accepted without key: %v", err)
	}
}

func TestRuleStoreRejectedSignatureFallsBackToBuiltin(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	rs := newRemoteRuleStore(t)
	rs.signed = priv
	rs.addPack("pack-signed", "1.0.0", testPackRuleTOML, nil)
	s := &RuleStoreService{Settings: stWithRuleStoreURL(rs.srv.URL + "/registry.json")}
	signer := ed25519Signer{pub: pub, enforced: true}
	s.signer = signer
	oldKey := defaultRuleStorePublicKey
	defaultRuleStorePublicKey = base64.StdEncoding.EncodeToString(pub)
	t.Cleanup(func() { defaultRuleStorePublicKey = oldKey })

	packs, err := s.ListRemotePacks()
	if err != nil {
		t.Fatalf("signed catalog should load: %v", err)
	}
	if len(packs) != 1 || packs[0].ID != "pack-signed" {
		t.Fatalf("packs: %+v", packs)
	}
	// 让缓存过期，第二个服务才会真的重新拉取（否则直接命中缓存）。
	saveCachedCatalog(cachedRuleCatalog{
		FetchedAt: time.Now().Add(-2 * ruleStoreTTL).UTC().Format(time.RFC3339),
		Source:    rs.srv.URL + "/registry.json",
		Catalog:   RuleCatalog{Version: 1},
	})

	// 换一把公钥：签名不再匹配，清单整体丢弃并回退内置空清单。
	s2 := &RuleStoreService{Settings: stWithRuleStoreURL(rs.srv.URL + "/registry.json")}
	otherPub, _, _ := ed25519.GenerateKey(rand.Reader)
	s2.signer = ed25519Signer{pub: otherPub, enforced: true}
	// 换公钥后不能拿同来源的旧缓存凑数，这里删掉缓存模拟「无缓存可用」。
	_ = os.Remove(ruleStoreCachePath())
	packs, err = s2.RefreshRemotePacks()
	if err == nil || !strings.Contains(err.Error(), "签名") {
		t.Fatalf("expected signature error, got %v", err)
	}
	if len(packs) != 0 {
		t.Fatalf("builtin fallback should be empty, got %+v", packs)
	}
}

func TestRulePackPreviewResolvesLocalPaths(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	cacheDir := filepath.Join(home, ".cache", "pack-test")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, "blob"), make([]byte, 4096), 0o644); err != nil {
		t.Fatal(err)
	}
	rs := newRemoteRuleStore(t)
	rs.addPack("pack-preview", "1.0.0", testPackRuleTOML, nil)
	s := &RuleStoreService{Settings: stWithRuleStoreURL(rs.srv.URL + "/registry.json")}
	old := ruleStoreDevMode
	ruleStoreDevMode = "1"
	t.Cleanup(func() { ruleStoreDevMode = old })

	prev, err := s.PreviewRulePack("pack-preview")
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	if len(prev.Rules) != 1 || !prev.WouldEnable || !prev.Verified {
		t.Fatalf("preview: %+v", prev)
	}
	rule := prev.Rules[0]
	if len(rule.Targets) != 1 || rule.Targets[0] != cacheDir {
		t.Fatalf("targets: %+v", rule.Targets)
	}
	if rule.MeasuredBytes < 4096 || prev.TotalBytes < 4096 {
		t.Fatalf("measured: rule=%d total=%d", rule.MeasuredBytes, prev.TotalBytes)
	}
	// 预览不应安装任何东西。
	if len(readRulePackLedger().Packs) != 0 {
		t.Fatal("preview must not install")
	}
}

func TestRuleStoreURLLegacyCacheAndDefault(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	if u, off := ruleStoreNormalizeSetting(""); off || u != defaultRuleStoreURL {
		t.Fatalf("empty → default, got %q off=%v", u, off)
	}
	if u, off := ruleStoreNormalizeSetting("off"); !off || u != "" {
		t.Fatalf("off should disable, got %q off=%v", u, off)
	}
	if u, err := ruleStoreValidateURL("https://example.com/rules"); err != nil || u != "https://example.com/rules" {
		t.Fatalf("repo dir url: %v", err)
	}
	if u, err := ruleStoreValidateURL("https://example.com/rules/"); err != nil || u != "https://example.com/rules/registry.json" {
		t.Fatalf("dir url should append registry.json: %q %v", u, err)
	}
	if _, err := ruleStoreValidateURL("http://example.com/registry.json"); err == nil {
		t.Fatal("public http should be rejected")
	}
	if _, err := ruleStoreValidateURL("http://127.0.0.1:8080/registry.json"); err != nil {
		t.Fatalf("loopback http should be allowed: %v", err)
	}
	// 缓存只对同一来源生效：切换地址后不复用旧清单。
	saveCachedCatalog(cachedRuleCatalog{
		FetchedAt: time.Now().UTC().Format(time.RFC3339),
		Source:    defaultRuleStoreURL,
		Catalog:   RuleCatalog{Version: 1, Packs: []RuleCatalogEntry{{ID: "cached-pack"}}},
	})
	s := &RuleStoreService{Settings: stWithRuleStoreURL("off")}
	packs, err := s.ListRemotePacks()
	if err != nil || len(packs) != 0 {
		t.Fatalf("off should ignore cache: %v %+v", err, packs)
	}
}

// 规则包注册表缓存在台账变化后必须失效，否则启停包不会生效。
func TestRulePackRegistryCacheInvalidates(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	path, _ := writeTestRulePack(t, map[string]string{
		"manifest.json":   testManifest("pack-cache", "1.0.0"),
		"rules/test.toml": testPackRuleTOML,
	})
	s := &RuleStoreService{}
	if msg := s.InstallLocalRulePack(path); msg != "" {
		t.Fatalf("install: %s", msg)
	}
	if reg, _ := enabledPackRegistry(); reg.FindRule("pack-test-cache") != nil {
		t.Fatal("disabled pack should not load")
	}
	if msg := s.SetRulePackEnabled("pack-cache", true); msg != "" {
		t.Fatalf("enable: %s", msg)
	}
	if reg, _ := enabledPackRegistry(); reg.FindRule("pack-test-cache") == nil {
		t.Fatal("cache not invalidated after enable")
	}
	if msg := s.UninstallRulePack("pack-cache"); msg != "" {
		t.Fatalf("uninstall: %s", msg)
	}
	if reg, _ := enabledPackRegistry(); reg.FindRule("pack-test-cache") != nil {
		t.Fatal("cache not invalidated after uninstall")
	}
}

var _ = runtime.GOOS
var _ = context.Background
var _ = io.Discard
