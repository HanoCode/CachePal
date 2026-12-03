//go:build dev

// 这些测试用 CACHEPAL_UPDATE_FEED 把更新源指向 httptest，只有 dev 构建才允许
// 覆盖更新源（正式构建固定使用编译期常量）。CI 里请用 `go test -tags dev`。

package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 发布流水线产出的文件名必须与客户端 AssetName 完全一致，否则 arm64 用户
// 会拿到「没有适用于本机的安装包」。
func TestAssetNameForReleaseArtifacts(t *testing.T) {
	cases := []struct{ goos, goarch, want string }{
		{"windows", "amd64", "CachePal-windows-amd64.exe"},
		{"windows", "arm64", "CachePal-windows-arm64.exe"},
		{"darwin", "amd64", "CachePal-darwin-amd64.zip"},
		{"darwin", "arm64", "CachePal-darwin-arm64.zip"},
		{"linux", "amd64", ""},
	}
	for _, c := range cases {
		if got := assetNameFor(c.goos, c.goarch); got != c.want {
			t.Errorf("assetNameFor(%q,%q) = %q, want %q", c.goos, c.goarch, got, c.want)
		}
	}
}

func TestVersionHelpers(t *testing.T) {
	if !Newer("0.2.0", "0.1.9") || Newer("0.1.9", "0.2.0") || Newer("0.1.0", "0.1.0") {
		t.Fatal("三段版本号比较错误")
	}
	if !Newer("0.2.0", "0.2.0-rc.1") || Newer("0.2.0-rc.1", "0.2.0") {
		t.Fatal("预发布版本应排在同号正式版之前")
	}
	if Newer("dev", "0.1.0") || parse("1.2") != nil || parse("1.2.x") != nil {
		t.Fatal("非法版本号不应参与比较")
	}
	if !Released("1.2.3") || Released("1.2.3-beta.1") || Released("dev") {
		t.Fatal("正式版判定错误")
	}
}

func TestValidateHTTPSURL(t *testing.T) {
	ok := []string{
		"https://cachepal.ecod.cc/api/latest",
		"http://127.0.0.1:8000/latest.json",
		"http://localhost:8000/latest.json",
		"http://[::1]:8000/latest.json",
	}
	for _, u := range ok {
		if err := validateHTTPSURL(u); err != nil {
			t.Errorf("应放行 %s: %v", u, err)
		}
	}
	bad := []string{
		"http://example.com/api/latest",
		"http://127.0.0.1.evil.com/latest.json",
		"https://user:pw@example.com/x",
		"ftp://example.com/x",
		"https:///x",
		"",
	}
	for _, u := range bad {
		if err := validateHTTPSURL(u); err == nil {
			t.Errorf("应拒绝 %s", u)
		}
	}
}

func TestBundleOf(t *testing.T) {
	if got := bundleOf("/Applications/CachePal.app/Contents/MacOS/cachepal"); got != "/Applications/CachePal.app" {
		t.Fatalf("bundleOf = %q", got)
	}
	if got := bundleOf("/usr/local/bin/cachepal"); got != "" {
		t.Fatalf("非 bundle 应返回空，得到 %q", got)
	}
}

func TestWritable(t *testing.T) {
	if !writable(t.TempDir()) {
		t.Fatal("临时目录应可写")
	}
	if writable(filepath.Join(t.TempDir(), "missing")) {
		t.Fatal("不存在的目录不应可写")
	}
}

// Windows 替换链路：挪旧 → 放新 → 启动时删除 .old。
func TestInstallWindowsReplaceAndCleanup(t *testing.T) {
	dir := t.TempDir()
	self := filepath.Join(dir, "cachepal.exe")
	staged := self + ".new"
	writeFile(t, self, "old-version")
	writeFile(t, staged, "new-version")

	if err := installWindows(self, staged); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, self); got != "new-version" {
		t.Fatalf("新版本未就位: %q", got)
	}
	if got := readFile(t, self+".old"); got != "old-version" {
		t.Fatalf("旧版本未保留到 .old: %q", got)
	}
	if _, err := os.Stat(staged); !os.IsNotExist(err) {
		t.Fatal("暂存文件应已被移走")
	}
	removeOldWindows(self)
	if _, err := os.Stat(self + ".old"); !os.IsNotExist(err) {
		t.Fatal(".old 应在启动清理中删除")
	}
}

// 放新失败时必须把旧程序放回原位，且不残留 .old。
func TestInstallWindowsRollsBack(t *testing.T) {
	dir := t.TempDir()
	self := filepath.Join(dir, "cachepal.exe")
	writeFile(t, self, "old-version")

	if err := installWindows(self, self+".new"); err == nil {
		t.Fatal("暂存文件缺失时应失败")
	}
	if got := readFile(t, self); got != "old-version" {
		t.Fatalf("回滚后旧程序应完好: %q", got)
	}
	if _, err := os.Stat(self + ".old"); !os.IsNotExist(err) {
		t.Fatal("回滚不应残留 .old")
	}
}

// Stage 必须按本机 AssetName 选包；缺失时 fail-closed，不下载任意资产。
func TestStageRejectsMissingAsset(t *testing.T) {
	rel := &Release{Version: "0.2.0", Assets: map[string]Asset{}}
	if _, err := Stage(context.Background(), rel, nil); err == nil || !strings.Contains(err.Error(), "没有适用于本机的安装包") {
		t.Fatalf("应拒绝缺少本机安装包的版本，得到 %v", err)
	}
}

func TestLatestParsesRelease(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"version":"v0.2.0","notes":"hello","url":"https://example.com","assets":{"CachePal-windows-arm64.exe":{"url":"https://example.com/a.exe","size":10,"sha256":"abc"}}}`))
	}))
	defer srv.Close()
	useTestClient(t, srv)
	t.Setenv("CACHEPAL_UPDATE_FEED", srv.URL)

	rel, err := Latest(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if rel.Version != "0.2.0" || rel.Notes != "hello" {
		t.Fatalf("解析结果错误: %#v", rel)
	}
	if _, ok := rel.Assets["CachePal-windows-arm64.exe"]; !ok {
		t.Fatal("应保留 arm64 资产")
	}
}

func TestLatestRejectsInvalidVersion(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"version":"not-a-version"}`))
	}))
	defer srv.Close()
	useTestClient(t, srv)
	t.Setenv("CACHEPAL_UPDATE_FEED", srv.URL)
	if _, err := Latest(context.Background()); err == nil {
		t.Fatal("无效版本号应被拒绝")
	}
}

func TestDownloadAndFetchVerifySHA256(t *testing.T) {
	payload := []byte("new-binary-content")
	sum := sha256.Sum256(payload)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(payload)
	}))
	defer srv.Close()
	useTestClient(t, srv)

	a := Asset{URL: srv.URL + "/a.exe", Size: int64(len(payload)), SHA256: hex.EncodeToString(sum[:])}
	path := filepath.Join(t.TempDir(), "a.exe")
	if err := Download(context.Background(), a, path, nil); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, path); got != string(payload) {
		t.Fatalf("下载内容错误: %q", got)
	}

	// 哈希不符：fetch 必须删除半成品；用 fetch 避免 Download 的重试退避拖慢测试。
	a.SHA256 = strings.Repeat("0", 64)
	badPath := filepath.Join(t.TempDir(), "bad.exe")
	if err := fetch(context.Background(), a, badPath, nil); err == nil {
		t.Fatal("SHA-256 不符应失败")
	}
	if _, err := os.Stat(badPath); !os.IsNotExist(err) {
		t.Fatal("校验失败应丢弃下载文件")
	}
}

func useTestClient(t *testing.T, srv *httptest.Server) {
	t.Helper()
	prev := client
	c := srv.Client()
	c.CheckRedirect = client.CheckRedirect
	c.Timeout = client.Timeout
	client = c
	t.Cleanup(func() { client = prev })
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
