package services

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/HanoCode/CachePal/internal/core/appcatalog"
)

// makePack 构造一个合法的软件信息库数据包（gzip 的 Catalog JSON）。
func makePack(t *testing.T, cat appcatalog.Catalog) []byte {
	t.Helper()
	body, err := json.Marshal(cat)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func sumOf(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// fakeDo 返回按 URL 分发的桩响应。
func fakeDo(routes map[string]struct {
	body []byte
	code int
}) func(*http.Client, *http.Request) (*http.Response, error) {
	return func(_ *http.Client, req *http.Request) (*http.Response, error) {
		r, ok := routes[req.URL.String()]
		if !ok {
			return &http.Response{StatusCode: http.StatusNotFound, Status: "404 Not Found", Body: io.NopCloser(strings.NewReader(""))}, nil
		}
		code := r.code
		if code == 0 {
			code = http.StatusOK
		}
		return &http.Response{
			StatusCode:    code,
			Status:        http.StatusText(code),
			Body:          io.NopCloser(bytes.NewReader(r.body)),
			ContentLength: int64(len(r.body)),
			Header:        http.Header{},
		}, nil
	}
}

// isolateCatalogStorage 把软件信息库的落盘路径指向临时目录。
// 不隔离的话，Update 成功会写到开发者的真实 ~/.cachepal/app-catalog/，
// 用测试构造的假数据覆盖真实缓存（开发中踩到过）。
func isolateCatalogStorage(t *testing.T) {
	t.Helper()
	restore := appcatalog.SetStoragePathForTest(t.TempDir())
	t.Cleanup(func() {
		_ = appcatalog.ClearRemotePack()
		restore()
	})
}

func testSettings(t *testing.T, feedURL string) *SettingsService {
	t.Helper()
	dir := t.TempDir()
	ss := &SettingsService{path: dir + "/settings.json"}
	st := ss.DefaultSettings()
	st.AppCatalogURL = feedURL
	if msg := ss.SaveSettings(st); msg != "" {
		t.Fatalf("SaveSettings: %s", msg)
	}
	return ss
}

func newTestCatalog() appcatalog.Catalog {
	return appcatalog.Catalog{
		Version: appcatalog.SchemaVersion,
		BuiltAt: "2026-12-02T00:00:00Z",
		Casks:   []appcatalog.Cask{{Token: "remote-only-token", Name: "Remote Only", Apps: []string{"Remote Only"}, Desc: "d"}},
	}
}

func TestAppCatalogUpdateInstallsVerifiedPack(t *testing.T) {
	isolateCatalogStorage(t)
	pack := makePack(t, newTestCatalog())
	list, _ := json.Marshal(catalogList{Current: &catalogListEntry{
		URL: "https://example.com/catalog.json.gz", SHA256: sumOf(pack),
	}})
	ss := testSettings(t, "https://example.com/api/app-catalog")
	// 先回到内置库，避免其他测试留下的 remote 状态触发「已是最新」短路。
	if err := appcatalog.ClearRemotePack(); err != nil {
		t.Fatalf("ClearRemotePack: %v", err)
	}
	svc := &AppCatalogService{Settings: ss, httpDo: fakeDo(map[string]struct {
		body []byte
		code int
	}{
		"https://example.com/api/app-catalog": {body: list},
		"https://example.com/catalog.json.gz": {body: pack},
	})}
	t.Cleanup(func() { appcatalog.SetCatalog(nil) })

	info, err := svc.Update()
	if err != nil {
		t.Fatalf("Update 失败: %v", err)
	}
	if info.Source != "remote" {
		t.Fatalf("更新后来源应为 remote，实际 %q", info.Source)
	}
	// Update 会落盘到 $HOME/.cachepal/app-catalog；清掉，避免影响同进程的其他测试。
	_ = appcatalog.ClearRemotePack()
	if info.SHA256 != sumOf(pack) {
		t.Fatal("校验值未回填")
	}
}

func TestAppCatalogUpdateRejectsMissingHash(t *testing.T) {
	isolateCatalogStorage(t)
	// 硬约束 9：缺少校验值时拒绝安装。
	pack := makePack(t, newTestCatalog())
	list, _ := json.Marshal(catalogList{Current: &catalogListEntry{URL: "https://example.com/pack.gz"}})
	ss := testSettings(t, "https://example.com/api")
	svc := &AppCatalogService{Settings: ss, httpDo: fakeDo(map[string]struct {
		body []byte
		code int
	}{
		"https://example.com/api":     {body: list},
		"https://example.com/pack.gz": {body: pack},
	})}
	if _, err := svc.Update(); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("缺少校验值应拒绝，实际错误: %v", err)
	}
}

func TestAppCatalogUpdateRejectsHashMismatch(t *testing.T) {
	isolateCatalogStorage(t)
	pack := makePack(t, newTestCatalog())
	list, _ := json.Marshal(catalogList{Current: &catalogListEntry{
		URL: "https://example.com/pack.gz", SHA256: strings.Repeat("a", 64),
	}})
	ss := testSettings(t, "https://example.com/api")
	svc := &AppCatalogService{Settings: ss, httpDo: fakeDo(map[string]struct {
		body []byte
		code int
	}{
		"https://example.com/api":     {body: list},
		"https://example.com/pack.gz": {body: pack},
	})}
	before := appcatalog.Status()
	if _, err := svc.Update(); err == nil || !strings.Contains(err.Error(), "校验失败") {
		t.Fatalf("哈希不匹配应拒绝，实际错误: %v", err)
	}
	if after := appcatalog.Status(); after.Active.SHA256 != before.Active.SHA256 {
		t.Fatal("失败的更新不应改变当前生效数据")
	}
}

func TestAppCatalogUpdateRequiresHTTPS(t *testing.T) {
	ss := testSettings(t, "http://insecure.example.com/api")
	svc := &AppCatalogService{Settings: ss}
	if _, err := svc.Update(); err == nil || !strings.Contains(err.Error(), "HTTPS") {
		t.Fatalf("非 HTTPS 地址应拒绝，实际错误: %v", err)
	}
}

func TestAppCatalogUpdateRejectsOversizeDeclared(t *testing.T) {
	list, _ := json.Marshal(catalogList{Current: &catalogListEntry{
		URL: "https://example.com/pack.gz", SHA256: strings.Repeat("a", 64), Size: catalogPackMax + 1,
	}})
	ss := testSettings(t, "https://example.com/api")
	svc := &AppCatalogService{Settings: ss, httpDo: fakeDo(map[string]struct {
		body []byte
		code int
	}{
		"https://example.com/api": {body: list},
	})}
	if _, err := svc.Update(); err == nil || !strings.Contains(err.Error(), "上限") {
		t.Fatalf("超出上限应拒绝，实际错误: %v", err)
	}
}

func TestAppCatalogInfoReportsBuiltin(t *testing.T) {
	// 索引是进程级全局状态，先把远程包清掉，回到内置库。
	if err := appcatalog.ClearRemotePack(); err != nil {
		t.Fatalf("ClearRemotePack: %v", err)
	}
	ss := testSettings(t, "")
	info := (&AppCatalogService{Settings: ss}).Info()
	if info.Source != "builtin" {
		t.Fatalf("清空远程包后来源应为 builtin，实际 %q", info.Source)
	}
	if info.Casks == 0 || info.Winget == 0 {
		t.Fatalf("内置库规模异常: %+v", info)
	}
	if len(info.Sources) == 0 {
		t.Fatal("应返回数据来源署名（BSD-2-Clause / MIT 要求）")
	}
	if info.Feed == "" {
		t.Fatal("应返回默认清单地址")
	}
}

func TestAppCatalogResetFallsBackToBuiltin(t *testing.T) {
	isolateCatalogStorage(t)
	pack := makePack(t, newTestCatalog())
	list, _ := json.Marshal(catalogList{Current: &catalogListEntry{
		URL: "https://example.com/pack.gz", SHA256: sumOf(pack),
	}})
	ss := testSettings(t, "https://example.com/api")
	svc := &AppCatalogService{Settings: ss, httpDo: fakeDo(map[string]struct {
		body []byte
		code int
	}{
		"https://example.com/api":     {body: list},
		"https://example.com/pack.gz": {body: pack},
	})}
	if _, err := svc.Update(); err != nil {
		t.Fatalf("Update 失败: %v", err)
	}
	if info := svc.Info(); info.Source != "remote" {
		t.Fatalf("更新后来源应为 remote，实际 %q", info.Source)
	}
	info, err := svc.Reset()
	if err != nil {
		t.Fatalf("Reset 失败: %v", err)
	}
	if info.Source != "builtin" || info.Casks == 0 {
		t.Fatalf("Reset 后应回到内置库，实际 %+v", info)
	}
}

// TestAppCatalogUpdateFromRepoDir 验证「仓库直连」模式：以 / 结尾的地址
// 会被当作数据目录，先取 .sha256 清单再下载数据包。这是默认的更新方式
// （数据文件随仓库分发，GitHub raw 不提供内容哈希，故单独发布清单）。
func TestAppCatalogUpdateFromRepoDir(t *testing.T) {
	isolateCatalogStorage(t)
	pack := makePack(t, newTestCatalog())
	sum := sumOf(pack)
	dir := "https://raw.githubusercontent.com/HanoCode/CachePal/main/internal/core/appcatalog/data/"
	ss := testSettings(t, dir)
	svc := &AppCatalogService{Settings: ss, httpDo: fakeDo(map[string]struct {
		body []byte
		code int
	}{
		// 清单与数据包同目录，格式与 sha256sum 输出一致。
		dir + catalogManifestName: {body: []byte(sum + "  catalog.json.gz\n")},
		dir + catalogPackName:     {body: pack},
	})}
	t.Cleanup(func() { appcatalog.SetCatalog(nil) })

	info, err := svc.Update()
	if err != nil {
		t.Fatalf("仓库直连更新失败: %v", err)
	}
	if info.Source != "remote" || info.SHA256 != sum {
		t.Fatalf("更新后状态不正确: %+v", info)
	}
}

// TestAppCatalogUpdateRepoDirRejectsBadManifest 验证清单异常时的拒绝行为。
func TestAppCatalogUpdateRepoDirRejectsBadManifest(t *testing.T) {
	dir := "https://example.com/data/"
	cases := map[string]string{
		"清单 404": "",           // 未注册 -> 404
		"清单内容非法": "not-a-hash", // 不是 64 位十六进制
		"清单为空":   "",           // 显式空响应
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			ss := testSettings(t, dir)
			routes := map[string]struct {
				body []byte
				code int
			}{}
			if name != "清单 404" {
				routes[dir+catalogManifestName] = struct {
					body []byte
					code int
				}{body: []byte(body)}
			}
			svc := &AppCatalogService{Settings: ss, httpDo: fakeDo(routes)}
			if _, err := svc.Update(); err == nil {
				t.Fatal("非法清单应被拒绝")
			}
		})
	}
}

func TestParseManifestHash(t *testing.T) {
	sum := strings.Repeat("ab", 32)
	cases := []struct{ in, want string }{
		{sum + "  catalog.json.gz\n", sum},
		{sum, sum},
		{"{\"sha256\":\"" + sum + "\"}", sum},
		{"", ""},
		{"zzz", ""},
		{strings.Repeat("g", 64), ""}, // 非十六进制
	}
	for _, c := range cases {
		if got := parseManifestHash(c.in); got != c.want {
			t.Errorf("parseManifestHash(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
