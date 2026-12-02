package services

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/HanoCode/CachePal/internal/core/appcatalog"
)

// 软件信息库的在线更新服务。
//
// 为什么默认不需要在线下载：内置库（Homebrew Cask 可操作子集 + winget 全量）
// 压缩后约 1 MB，随安装包分发对体积影响可忽略，因此默认全局可用、断网可用。
// 在线更新只用于跟上上游数据变化，由用户显式触发。
//
// 安全语义与规则商店（rule_store.go）保持一致，并额外满足 AGENTS.md 硬约束 9：
//   - 只允许 HTTPS，不跟随到非 HTTPS 地址；
//   - 清单必须提供 SHA-256，缺失即拒绝安装（不允许「无校验值」的降级）；
//   - 包大小有上限，下载过程限流；
//   - 校验通过才落盘与替换内存索引，失败保留原数据并返回可读错误。

const (
	// catalogListMax 是清单响应体上限。
	catalogListMax = 1 << 20 // 1 MB
	// catalogPackMax 是数据包上限；实测内置库约 1 MB，留足增长空间。
	catalogPackMax = 16 << 20 // 16 MB

	// 默认数据源：本仓库的 GitHub 文件（raw 直链）。
	//
	// 软件信息库的数据文件随代码一起提交在仓库里：
	//
	//	internal/core/appcatalog/data/catalog.json.gz         数据包本体
	//	internal/core/appcatalog/data/catalog.json.gz.sha256  内容校验清单
	//
	// 「检查更新」直接从这里下载，不需要自建服务端。GitHub raw 不提供内容哈希，
	// 因此校验值单独发布为 .sha256 清单文件，客户端先取清单再下载数据包比对。
	// 后续若迁移到官网，只需把 appCatalogURL 换成一个返回
	// {"current":{"url":"…","sha256":"…"}} 的接口即可（见 resolveEntry）。
	defaultCatalogRepoRaw = "https://raw.githubusercontent.com/HanoCode/CachePal/main/internal/core/appcatalog/data/"
	// catalogPackName 是数据包文件名。
	catalogPackName = "catalog.json.gz"
	// catalogManifestName 是校验清单文件名。
	catalogManifestName = "catalog.json.gz.sha256"
)

// catalogListEntry 是清单里的一个数据包。
type catalogListEntry struct {
	Version string `json:"version"`
	URL     string `json:"url"`
	SHA256  string `json:"sha256"`
	Size    int64  `json:"size,omitempty"`
	BuiltAt string `json:"builtAt,omitempty"`
}

// catalogList 是清单根结构。兼容直接返回单个 entry 的写法。
type catalogList struct {
	// Current 指向当前应使用的数据包。
	Current *catalogListEntry `json:"current,omitempty"`
	// Packs 是可选的多版本列表（取第一个作为 current 的兜底）。
	Packs []catalogListEntry `json:"packs,omitempty"`
}

// AppCatalogInfoDTO 是设置页展示用的状态。
type AppCatalogInfoDTO struct {
	// Source 为 builtin 或 remote。
	Source string `json:"source"`
	// BuiltAt 是数据生成时间。
	BuiltAt string `json:"builtAt"`
	// Casks / Winget / ZapPaths 是数据规模。
	Casks    int `json:"casks"`
	Winget   int `json:"winget"`
	ZapPaths int `json:"zapPaths"`
	// SHA256 是当前远程包的校验值（内置库为空）。
	SHA256 string `json:"sha256,omitempty"`
	// FetchedAt 是远程包下载时间。
	FetchedAt string `json:"fetchedAt,omitempty"`
	// Feed 是当前使用的数据源地址。
	Feed string `json:"feed"`
	// Sources 是数据来源与许可证署名。
	Sources []appcatalog.Source `json:"sources"`
}

// AppCatalogService 提供软件信息库的状态查询与在线更新。
type AppCatalogService struct {
	Settings *SettingsService
	httpDo   func(*http.Client, *http.Request) (*http.Response, error)
}

var catalogClient = &http.Client{
	Timeout: 2 * time.Minute,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("下载重定向次数过多")
		}
		if req.URL.Scheme != "https" || req.URL.Host == "" {
			return fmt.Errorf("软件信息库必须通过 HTTPS 下载，拒绝重定向到 %q", req.URL.Redacted())
		}
		return nil
	},
}

func (s *AppCatalogService) do(req *http.Request) (*http.Response, error) {
	if s.httpDo != nil {
		return s.httpDo(catalogClient, req)
	}
	return catalogClient.Do(req)
}

// feedURL 返回数据源地址：设置覆盖 → 默认（本仓库数据目录）。
func (s *AppCatalogService) feedURL() string {
	if s != nil && s.Settings != nil {
		if u := strings.TrimSpace(s.Settings.LoadSettings().AppCatalogURL); u != "" {
			return u
		}
	}
	return defaultCatalogRepoRaw
}

// Info 返回当前生效的软件信息库状态（只读，不发网络请求）。
func (s *AppCatalogService) Info() AppCatalogInfoDTO {
	st := appcatalog.Status()
	return AppCatalogInfoDTO{
		Source:    st.Active.Source,
		BuiltAt:   st.Active.BuiltAt,
		Casks:     st.Active.Casks,
		Winget:    st.Active.Winget,
		ZapPaths:  st.Active.ZapPaths,
		SHA256:    st.Active.SHA256,
		FetchedAt: st.Active.FetchedAt,
		Feed:      s.feedURL(),
		Sources:   appcatalog.Sources,
	}
}

// Update 下载并校验最新数据包，成功后立即生效并持久化。
// 返回更新后的状态；任何一步失败都保留原数据。
//
// 支持两种数据源，按地址自动识别：
//   - 仓库目录地址（默认）：以 / 结尾，下载同目录的清单与数据包；
//   - JSON 清单接口（迁移官网后用）：返回 {"current":{"url","sha256"}}。
func (s *AppCatalogService) Update() (AppCatalogInfoDTO, error) {
	feed := s.feedURL()
	parsed, err := url.Parse(feed)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return s.Info(), errors.New("软件信息库地址必须是 HTTPS URL")
	}

	entry, err := s.resolveEntry(feed)
	if err != nil {
		return s.Info(), err
	}
	// 硬约束 9：缺少校验值一律拒绝。
	sum := strings.ToLower(strings.TrimSpace(entry.SHA256))
	if len(sum) != 64 {
		return s.Info(), errors.New("数据源未提供有效的 SHA-256 校验值，已拒绝安装")
	}

	packURL, err := url.Parse(entry.URL)
	if err != nil || packURL.Scheme != "https" || packURL.Host == "" {
		return s.Info(), errors.New("数据包地址必须是 HTTPS URL")
	}
	// 已经是最新数据时不必重复下载（内置库版本与远端一致的情况很常见）。
	if cur := appcatalog.Status().Active; cur.SHA256 == sum {
		return s.Info(), errAlreadyLatest
	}
	raw, err := s.download(packURL.String(), entry.Size)
	if err != nil {
		return s.Info(), err
	}
	// 下载后先算一遍，给出更明确的错误再交给 appcatalog 复核。
	got := sha256.Sum256(raw)
	if hex.EncodeToString(got[:]) != sum {
		return s.Info(), errors.New("数据包校验失败，已拒绝安装（文件可能损坏或被篡改）")
	}

	meta, err := appcatalog.SetRemotePack(raw, sum)
	if err != nil {
		return s.Info(), err
	}
	// 落盘失败不影响本次会话生效，但要如实告知用户下次启动会回退。
	if err := appcatalog.SaveRemotePack(raw, meta); err != nil {
		return s.Info(), fmt.Errorf("数据已生效，但写入缓存失败（重启后会回退到内置库）：%w", err)
	}
	return s.Info(), nil
}

// errAlreadyLatest 表示远端数据与当前生效数据一致。
var errAlreadyLatest = errors.New("软件信息库已是最新")

// IsAlreadyLatest 供上层判断 Update 的返回值是否只是「无更新」。
func IsAlreadyLatest(err error) bool { return errors.Is(err, errAlreadyLatest) }

// resolveEntry 根据地址形态取得数据包的地址与校验值。
func (s *AppCatalogService) resolveEntry(feed string) (catalogListEntry, error) {
	if strings.HasSuffix(feed, "/") {
		return s.resolveRepoDir(feed)
	}
	return s.fetchList(feed)
}

// resolveRepoDir 从仓库目录读取校验清单，拼出数据包地址。
// 清单文件是纯文本（`<sha256>  catalog.json.gz`），与数据包同目录发布。
func (s *AppCatalogService) resolveRepoDir(dir string) (catalogListEntry, error) {
	manifestURL := dir + catalogManifestName
	req, err := http.NewRequest(http.MethodGet, manifestURL, nil)
	if err != nil {
		return catalogListEntry{}, err
	}
	res, err := s.do(req)
	if err != nil {
		return catalogListEntry{}, fmt.Errorf("无法连接软件信息库：%w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return catalogListEntry{}, fmt.Errorf("读取校验清单失败：%s（数据源可能尚未发布）", res.Status)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, 8<<10))
	if err != nil {
		return catalogListEntry{}, err
	}
	sum := parseManifestHash(string(body))
	if sum == "" {
		return catalogListEntry{}, errors.New("校验清单格式无法识别，已拒绝安装")
	}
	return catalogListEntry{URL: dir + catalogPackName, SHA256: sum}, nil
}

// parseManifestHash 从清单文本解析 SHA-256（兼容 sha256sum 输出与 JSON 元信息）。
func parseManifestHash(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	if strings.HasPrefix(text, "{") {
		var e struct {
			SHA256 string `json:"sha256"`
		}
		if json.Unmarshal([]byte(text), &e) == nil {
			text = e.SHA256
		}
	}
	if i := strings.IndexAny(text, " \t\n"); i > 0 {
		text = text[:i]
	}
	h := strings.ToLower(strings.TrimSpace(text))
	if len(h) != 64 {
		return ""
	}
	for _, r := range h {
		if !strings.ContainsRune("0123456789abcdef", r) {
			return ""
		}
	}
	return h
}

// Reset 删除缓存的远程数据包，回退到内置库。
func (s *AppCatalogService) Reset() (AppCatalogInfoDTO, error) {
	if err := appcatalog.ClearRemotePack(); err != nil {
		return s.Info(), err
	}
	return s.Info(), nil
}

// fetchList 拉取并解析清单。
func (s *AppCatalogService) fetchList(feed string) (catalogListEntry, error) {
	req, err := http.NewRequest(http.MethodGet, feed, nil)
	if err != nil {
		return catalogListEntry{}, err
	}
	req.Header.Set("Accept", "application/json")
	res, err := s.do(req)
	if err != nil {
		return catalogListEntry{}, fmt.Errorf("无法连接软件信息库：%w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return catalogListEntry{}, fmt.Errorf("软件信息库返回 %s", res.Status)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, catalogListMax+1))
	if err != nil {
		return catalogListEntry{}, err
	}
	if len(body) > catalogListMax {
		return catalogListEntry{}, errors.New("软件信息库清单过大")
	}
	// 兼容两种写法：{"current":{...}} 或直接一个 entry。
	var list catalogList
	if json.Unmarshal(body, &list) == nil {
		if list.Current != nil {
			return *list.Current, nil
		}
		if len(list.Packs) > 0 {
			return list.Packs[0], nil
		}
	}
	var single catalogListEntry
	if json.Unmarshal(body, &single) == nil && single.URL != "" {
		return single, nil
	}
	return catalogListEntry{}, errors.New("软件信息库清单格式无法识别")
}

// download 下载数据包，带大小上限与 Content-Length 预检。
func (s *AppCatalogService) download(packURL string, declaredSize int64) ([]byte, error) {
	if declaredSize > catalogPackMax {
		return nil, fmt.Errorf("数据包大小 %d 字节超出上限", declaredSize)
	}
	req, err := http.NewRequest(http.MethodGet, packURL, nil)
	if err != nil {
		return nil, err
	}
	res, err := s.do(req)
	if err != nil {
		return nil, fmt.Errorf("下载软件信息库失败：%w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("下载软件信息库失败：%s", res.Status)
	}
	if res.ContentLength > catalogPackMax {
		return nil, errors.New("数据包过大，已终止下载")
	}
	buf := make([]byte, 0, 1<<20)
	tmp := make([]byte, 64<<10)
	for {
		n, err := res.Body.Read(tmp)
		if n > 0 {
			buf = append(buf, tmp[:n]...)
			if len(buf) > catalogPackMax {
				return nil, errors.New("数据包过大，已终止下载")
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("下载软件信息库失败：%w", err)
		}
	}
	if len(buf) == 0 {
		return nil, errors.New("下载到的数据包为空")
	}
	return buf, nil
}
