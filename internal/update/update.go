// Package update 负责 CachePal 的在线更新：读取更新源、下载并校验安装包、替换当前程序。
// 流程参考 magpie：更新源返回最新版本号、更新说明，以及每个安装包的下载地址、大小和 SHA-256。
// 下载完成后先校验哈希，校验通过才会安装；安装失败会尽量把旧版本放回原位。
package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Version 是本次构建的版本号，由构建时的 -ldflags "-X github.com/HanoCode/CachePal/internal/update.Version=0.1.0" 注入。
// 开发构建保持 "dev"，不参与自动更新。
var Version = "dev"

// defaultFeed 是更新源地址，由服务器提供 /api/latest 接口（接口规范见 docs/update-api.md）。
const defaultFeed = "https://cachepal.ecod.cc/api/latest"

// Feed 返回更新源地址。正式构建固定使用 defaultFeed；只有 dev 构建
// （-tags dev）才允许用 CACHEPAL_UPDATE_FEED 覆盖，供端到端测试使用。
func Feed() string {
	if f := feedOverride(); f != "" {
		return f
	}
	return defaultFeed
}

// ErrNotWritable 表示程序所在的文件夹不可写，无法自动替换。
var ErrNotWritable = errors.New("没有权限替换程序所在的文件夹，请到下载页手动下载新版本")

// ErrNotBundle 表示 macOS 下程序不是从 .app 启动，无法自动替换。
var ErrNotBundle = errors.New("当前不是从 .app 启动，无法自动更新，请到下载页手动下载")

// ErrNotSupported 表示当前平台暂不支持自动更新。
var ErrNotSupported = errors.New("当前平台暂不支持自动更新")

// Release 是一个已发布的版本。
type Release struct {
	Version string           `json:"version"`
	Notes   string           `json:"notes"`
	URL     string           `json:"url"`
	Assets  map[string]Asset `json:"assets"`
}

// Asset 是版本中的一个可下载文件。
type Asset struct {
	URL    string `json:"url"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

var client = &http.Client{
	Timeout: 10 * time.Minute,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("更新下载重定向次数过多")
		}
		if req.URL.Host == "" || (req.URL.Scheme != "https" && !isLoopbackHost(req.URL.Hostname())) {
			return fmt.Errorf("更新下载必须使用 HTTPS，拒绝重定向到 %q", req.URL.Redacted())
		}
		return nil
	},
}

// validateHTTPSURL 要求更新源/资产地址为带主机的 HTTPS URL。
// 唯一例外是显式指向本机回环地址的 http URL：仅供 scripts/test-update.ps1
// 等本地端到端测试脚本使用；公网 http 一律拒绝。
func validateHTTPSURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return err
	}
	if u.Host == "" {
		return errors.New("更新源必须带有主机")
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && isLoopbackHost(u.Hostname())) {
		return errors.New("更新源必须使用 HTTPS")
	}
	if u.User != nil {
		return errors.New("更新源地址不得内嵌用户名或密码")
	}
	return nil
}

// isLoopbackHost 只识别字面回环地址，不做 DNS 解析，避免域名伪装。
func isLoopbackHost(host string) bool {
	return host == "127.0.0.1" || host == "::1" || strings.EqualFold(host, "localhost")
}

// Latest 向更新源询问最新版本。
func Latest(ctx context.Context) (*Release, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := validateHTTPSURL(Feed()); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, Feed(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("无法连接更新源：%w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("更新源返回 %s", res.Status)
	}
	var rel Release
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&rel); err != nil {
		return nil, fmt.Errorf("更新信息格式错误：%w", err)
	}
	rel.Version = strings.TrimPrefix(strings.TrimSpace(rel.Version), "v")
	if parse(rel.Version) == nil {
		return nil, fmt.Errorf("更新源的版本号无效：%q", rel.Version)
	}
	return &rel, nil
}

// semver 是解析后的版本号：三段数字加可选的预发布标识。
type semver struct {
	n   [3]int
	pre string
}

func parse(v string) *semver {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	v, _, _ = strings.Cut(v, "+") // 构建元数据不参与比较
	v, pre, _ := strings.Cut(v, "-")
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return nil
	}
	s := &semver{pre: pre}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return nil
		}
		s.n[i] = n
	}
	return s
}

// Newer 报告版本 a 是否新于版本 b。预发布版本排在同号正式版之前。
func Newer(a, b string) bool {
	x, y := parse(a), parse(b)
	if x == nil || y == nil {
		return false
	}
	for i := range 3 {
		if x.n[i] != y.n[i] {
			return x.n[i] > y.n[i]
		}
	}
	switch {
	case x.pre == y.pre:
		return false
	case x.pre == "":
		return true
	case y.pre == "":
		return false
	}
	return x.pre > y.pre
}

// Released 报告 v 是否为正式发布版本。开发构建（"dev"）不参与更新。
func Released(v string) bool {
	s := parse(v)
	return s != nil && s.pre == ""
}

// AssetName 返回本机应下载的安装包文件名：Windows 是可执行文件，macOS 是 .app 压缩包。
func AssetName() string { return assetNameFor(runtime.GOOS, runtime.GOARCH) }

// assetNameFor 与发布流水线产出的文件名保持一致；拆出 goos/goarch 便于
// 在非 Windows 环境验证 amd64 / arm64 的命名。
func assetNameFor(goos, goarch string) string {
	switch goos {
	case "windows":
		return "CachePal-windows-" + goarch + ".exe"
	case "darwin":
		return "CachePal-darwin-" + goarch + ".zip"
	}
	return ""
}

// selfPath 返回当前可执行文件的真实路径（解析符号链接）。
func selfPath() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	return exe, nil
}

// bundleOf 返回 exe 所在的 .app 路径；不在 .app 内时返回空字符串。
func bundleOf(exe string) string {
	const marker = ".app/Contents/MacOS/"
	i := strings.Index(exe, marker)
	if i < 0 {
		return ""
	}
	return exe[:i+len(".app")]
}

// writable 报告 dir 是否可写：实际创建并删除一个临时文件来检查。
func writable(dir string) bool {
	f, err := os.CreateTemp(dir, ".cachepal-write-test-*")
	if err != nil {
		return false
	}
	name := f.Name()
	f.Close()
	os.Remove(name)
	return true
}

// CanReplace 报告本程序能否自动替换自己：Windows 需要所在文件夹可写；
// macOS 需要从 .app 启动，且 .app 所在文件夹可写。
func CanReplace() bool {
	self, err := selfPath()
	if err != nil {
		return false
	}
	switch runtime.GOOS {
	case "windows":
		return writable(filepath.Dir(self))
	case "darwin":
		b := bundleOf(self)
		return b != "" && writable(filepath.Dir(b))
	}
	return false
}

// Download 把资产下载到 path 并校验 SHA-256，网络中断时最多重试两次。
// progress 可为 nil，下载过程中会被反复调用，报告已下载字节数与总字节数。
func Download(ctx context.Context, a Asset, path string, progress func(done, total int64)) error {
	if a.URL == "" {
		return errors.New("更新源缺少下载地址")
	}
	if a.SHA256 == "" {
		return errors.New("更新源未提供校验值，已拒绝安装")
	}
	if err := validateHTTPSURL(a.URL); err != nil {
		return err
	}
	var err error
	for try := 0; try < 3; try++ {
		if try > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Duration(try) * 2 * time.Second):
			}
		}
		if err = fetch(ctx, a, path, progress); err == nil || ctx.Err() != nil {
			break
		}
	}
	return err
}

func fetch(ctx context.Context, a Asset, path string, progress func(done, total int64)) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.URL, nil)
	if err != nil {
		return err
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("下载失败：%s", res.Status)
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	h := sha256.New()
	total := res.ContentLength
	if total <= 0 {
		total = a.Size
	}
	body := &counter{r: res.Body, total: total, report: progress}
	_, err = io.Copy(io.MultiWriter(f, h), body)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), a.SHA256) {
		err = errors.New("安装包校验失败（SHA-256 不一致），已丢弃")
	}
	// 哈希来自更新源，只能防传输损坏；平台签名把信任锚点提升到证书。
	if err == nil {
		err = verifyDownloadSignature(ctx, path)
	}
	if err != nil {
		os.Remove(path)
	}
	return err
}

// counter 在读取时报告进度。
type counter struct {
	r           io.Reader
	done, total int64
	report      func(done, total int64)
}

func (c *counter) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.done += int64(n)
	if c.report != nil {
		c.report(c.done, c.total)
	}
	return n, err
}

// Stage 把新版本下载到可替换的位置，返回待安装的路径。
// Windows 返回与当前 exe 同目录的 .new 文件；macOS 返回解压后的 CachePal.app。
func Stage(ctx context.Context, rel *Release, progress func(done, total int64)) (string, error) {
	name := AssetName()
	if name == "" {
		return "", ErrNotSupported
	}
	a, ok := rel.Assets[name]
	if !ok {
		return "", fmt.Errorf("版本 %s 没有适用于本机的安装包（%s）", rel.Version, name)
	}
	self, err := selfPath()
	if err != nil {
		return "", err
	}
	switch runtime.GOOS {
	case "windows":
		if !writable(filepath.Dir(self)) {
			return "", ErrNotWritable
		}
		staged := self + ".new"
		if err := Download(ctx, a, staged, progress); err != nil {
			return "", err
		}
		return staged, nil
	case "darwin":
		bundle := bundleOf(self)
		if bundle == "" {
			return "", ErrNotBundle
		}
		parent := filepath.Dir(bundle)
		if !writable(parent) {
			return "", ErrNotWritable
		}
		dir, err := os.MkdirTemp(parent, ".cachepal-update-")
		if err != nil {
			return "", err
		}
		zip := filepath.Join(dir, name)
		if err := Download(ctx, a, zip, progress); err != nil {
			os.RemoveAll(dir)
			return "", err
		}
		out := filepath.Join(dir, "app")
		if b, err := exec.CommandContext(ctx, "ditto", "-x", "-k", zip, out).CombinedOutput(); err != nil {
			os.RemoveAll(dir)
			return "", fmt.Errorf("解压失败：%v: %s", err, b)
		}
		app := filepath.Join(out, "CachePal.app")
		if err := verifyBundleSignature(ctx, app); err != nil {
			os.RemoveAll(dir)
			return "", err
		}
		return app, nil
	}
	return "", ErrNotSupported
}

// Install 用暂存的新版本替换当前程序。
// Windows 允许改名正在运行的 exe：先把当前 exe 挪到 .old，再把新文件放到原位，失败则放回。
// 杀毒软件或同步盘占用文件时会短暂重试。
func Install(staged string) error {
	self, err := selfPath()
	if err != nil {
		return err
	}
	switch runtime.GOOS {
	case "windows":
		return installWindows(self, staged)
	case "darwin":
		bundle := bundleOf(self)
		if bundle == "" {
			return ErrNotBundle
		}
		old := bundle + ".old"
		os.RemoveAll(old)
		if err := os.Rename(bundle, old); err != nil {
			return fmt.Errorf("无法挪开当前程序：%w", err)
		}
		if err := os.Rename(staged, bundle); err != nil {
			os.Rename(old, bundle) // 放回原来的程序
			return fmt.Errorf("无法放入新版本：%w", err)
		}
		// staged 形如 <临时目录>/app/CachePal.app，安装后临时目录已无用
		os.RemoveAll(filepath.Dir(filepath.Dir(staged)))
		return nil
	}
	return ErrNotSupported
}

// installWindows 是 Windows 替换链路的纯文件操作，不含平台判断，
// 便于在非 Windows 环境对「挪旧 → 放新 → 失败回滚」做单测。
func installWindows(self, staged string) error {
	old := self + ".old"
	os.Remove(old)
	if err := moveWithRetry(self, old); err != nil {
		os.Remove(staged)
		return fmt.Errorf("无法挪开当前程序（可能被杀毒软件或同步盘占用），请稍后重试：%w", err)
	}
	if err := os.Rename(staged, self); err != nil {
		_ = os.Rename(old, self) // 放回原来的程序
		return fmt.Errorf("无法放入新版本：%w", err)
	}
	return nil
}

func removeOldWindows(self string) { os.Remove(self + ".old") }

// moveWithRetry 重命名文件，被占用时稍后重试几次。
func moveWithRetry(from, to string) error {
	var err error
	for i := 0; i < 6; i++ {
		if err = os.Rename(from, to); err == nil {
			return nil
		}
		time.Sleep(time.Duration(i+1) * 300 * time.Millisecond)
	}
	return err
}

// Self 返回当前程序路径。安装前调用并保存：Windows 改名后，os.Executable 可能仍指向旧文件。
func Self() (string, error) { return selfPath() }

// Relaunch 启动 self 指向的新版本（安装前取得的路径）。调用方随后退出当前进程。
// macOS 上直接打开 .app；旧进程退出前启动新版是 OS 的正常行为，不再用 shell
// 等待循环，避免路径中的 shell 元字符被解释。
func Relaunch(self string) error {
	bundle := bundleOf(self)
	if bundle == "" {
		bundle = self
	}
	if runtime.GOOS == "darwin" {
		return exec.Command("open", bundle).Start()
	}
	return exec.Command(self).Start()
}

// RemoveOld 删除上一次更新留下的旧版本文件。启动时调用，此时旧进程已经退出。
func RemoveOld() {
	self, err := selfPath()
	if err != nil {
		return
	}
	if runtime.GOOS == "darwin" {
		if b := bundleOf(self); b != "" {
			os.RemoveAll(b + ".old")
		}
		return
	}
	removeOldWindows(self)
}
