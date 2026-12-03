package services

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/HanoCode/CachePal/internal/core/rule"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// 远程规则商店：清单拉取（官方源 → 本地缓存 → 内置清单兜底）、规则包下载、
// sha256 校验、zip 解压白名单、安装台账与启用/卸载。规则包只含 TOML 数据，
// 不含可执行代码；安装前后各校验一次并禁止 Command 字段。
//
// 与软件信息库（appcatalog_service.go）保持同一套安全语义：只允许 HTTPS
// （本机回环地址除外）、缺少 sha256 一律拒绝、重定向不得降级到 http。
// 接口规范见 docs/rule-store-api.md。
//
//go:embed rule_store_catalog.json
var builtinRuleCatalog []byte

const (
	ruleStoreTTL      = 6 * time.Hour
	ruleStoreMaxList  = 1 << 20  // 清单 1 MB
	ruleStoreMaxPack  = 16 << 20 // 规则包 16 MB
	ruleStoreMaxEntry = 1 << 20  // 单文件 1 MB
	ruleStoreMaxFiles = 64

	// defaultRuleStoreURL 是官方规则商店清单地址。
	//
	// 规则包与清单随代码提交在仓库的 rules/ 目录，由 scripts/rulepack 生成
	// （规则包本身不进 Git，只提交 registry.json）：
	//
	//	rules/registry.json          清单（含每个包的 sha256）
	//	rules/packs/<id>-<ver>.zip   规则包，默认从 GitHub Release 的 rulepacks 分支下载
	//
	// 这里用 raw 直链而不是 Releases API：无需鉴权，与软件信息库一致。
	// 迁移到官网时只需改这一个常量，用户设置里的地址仍然优先。
	defaultRuleStoreURL = "https://raw.githubusercontent.com/HanoCode/CachePal/main/rules/registry.json"

	// ruleStoreDefaultURLKey 是「使用默认来源」的标记值；与空串等价。
	// 用户设置里填 off / none / 关闭 表示彻底关闭远程商店（只用内置与本地包）。
	ruleStoreDefaultURLKey = "default"

	// rulePackEnabledByDefault 是已验签为 CachePal 官方的包安装后是否直接启用。
	// 第三方包安装后先停用，由用户确认后再启用（见 RulePackPreviewDTO）。
	rulePackEnabledByDefault = true
)

var (
	rulePackIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,63}$`)
	ruleFileRe   = regexp.MustCompile(`^[A-Za-z0-9._-]+\.toml$`)

	// ruleStoreClient 与 catalogClient 一样限制重定向：不允许被引导到 http。
	ruleStoreClient = &http.Client{
		Timeout: 60 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("下载重定向次数过多")
			}
			if req.URL.Scheme != "https" && !ruleStoreAllowHTTP(req.URL) {
				return fmt.Errorf("规则商店只允许通过 HTTPS 下载，拒绝重定向到 %q", req.URL.Redacted())
			}
			return nil
		},
	}
)

// RuleCatalogEntry 是远程清单中的一条规则包记录。
// 新增字段全部可选，旧版客户端解析时会忽略，因此清单可以先行发布。
type RuleCatalogEntry struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Description string `json:"description"`
	Author      string `json:"author,omitempty"`
	URL         string `json:"url"`
	SHA256      string `json:"sha256"`
	RuleCount   int    `json:"ruleCount,omitempty"`
	Homepage    string `json:"homepage,omitempty"`

	// MinAppVersion 是本包要求的最低客户端版本（不带 v）。低于该版本拒绝安装：
	// 包内可能出现旧客户端看不懂的 TOML 字段，静默忽略会造成语义漂移。
	MinAppVersion string `json:"minAppVersion,omitempty"`
	// Platforms 是本包适用的平台（darwin / linux / windows）；空表示全平台。
	Platforms []string `json:"platforms,omitempty"`
	// Category / Tags 仅用于列表分组与筛选。
	Category string   `json:"category,omitempty"`
	Tags     []string `json:"tags,omitempty"`
	// Verified 表示该包由 CachePal 官方发布（与清单签名一起构成信任链）。
	Verified bool `json:"verified,omitempty"`
	// Warnings 是安装前展示给用户的提示（例如包含大体积目录）。
	Warnings []string `json:"warnings,omitempty"`
}

// RuleCatalog 是远程清单结构。
type RuleCatalog struct {
	Version int                `json:"version"`
	Packs   []RuleCatalogEntry `json:"packs"`
	// GeneratedAt 是清单生成时间，仅展示用途。
	GeneratedAt string `json:"generatedAt,omitempty"`
	// Revoked 是已撤回的规则包 ID：已安装的仍可停用，但不再允许安装或更新。
	Revoked []string `json:"revoked,omitempty"`
	// Signature 是清单签名（Ed25519，base64），由官方源发布时提供。
	// 存在时字段必然校验：签名无效的清单整体丢弃并回退缓存。
	Signature *RuleCatalogSignature `json:"signature,omitempty"`
}

// RuleCatalogSignature 是清单的分离签名。断言内容是去掉 signature 后的清单 JSON。
type RuleCatalogSignature struct {
	Alg string `json:"alg"` // 目前只有 ed25519
	Key string `json:"key"` // 公钥指纹：sha256(公钥) 前 16 位十六进制
	Sig string `json:"sig"` // base64(签名)
}

// RulePackManifest 是 zip 包内自带的 manifest.json。
type RulePackManifest struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Description string `json:"description,omitempty"`
	Author      string `json:"author,omitempty"`
	RuleCount   int    `json:"ruleCount,omitempty"`

	// SourcePackID 与 SourceSHA256 由发布工具（scripts/rulepack）写入，记录
	// 生成该产物时的清单条目。仅备份用途，客户端不据此做任何信任判断。
	SourcePackID string `json:"sourcePackId,omitempty"`
	SourceSHA256 string `json:"sourceSHA256,omitempty"`
}

// InstalledRulePack 是本机安装台账中的一条记录。
type InstalledRulePack struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Description string `json:"description,omitempty"`
	Author      string `json:"author,omitempty"`
	SHA256      string `json:"sha256"`
	Source      string `json:"source,omitempty"` // remote / local
	InstalledAt string `json:"installedAt"`
	Enabled     bool   `json:"enabled"`
	// Verified 记录安装时清单是否为官方来源（本地导入为 false）。
	Verified bool `json:"verified,omitempty"`
}

// RulePackLedger 是安装台账。
type RulePackLedger struct {
	Version int                 `json:"version"`
	Packs   []InstalledRulePack `json:"packs"`
}

// RemotePackDTO 是远程商店列表展示用的一条记录，带本机安装状态。
type RemotePackDTO struct {
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	Version          string   `json:"version"`
	Description      string   `json:"description"`
	Author           string   `json:"author,omitempty"`
	Homepage         string   `json:"homepage,omitempty"`
	RuleCount        int      `json:"ruleCount"`
	Category         string   `json:"category,omitempty"`
	Tags             []string `json:"tags,omitempty"`
	Platforms        []string `json:"platforms,omitempty"`
	Verified         bool     `json:"verified"`
	Warnings         []string `json:"warnings,omitempty"`
	Installed        bool     `json:"installed"`
	InstalledVersion string   `json:"installedVersion,omitempty"`
	Enabled          bool     `json:"enabled"`
	UpdateAvailable  bool     `json:"updateAvailable"`
	// Blocked 非空表示本机不能安装或更新该包，内容是给用户看的原因：
	// 已被撤回、客户端版本过低、不适用于本机平台。
	Blocked string `json:"blocked,omitempty"`
	// Revoked 表示清单已撤回该包；已安装的仍可停用或卸载。
	Revoked bool `json:"revoked"`
}

// RuleStoreStatusDTO 是远程商店的数据源与可用性状态。
type RuleStoreStatusDTO struct {
	// URL 是当前实际使用的清单地址；Off 为真时为空。
	URL string `json:"url"`
	// DefaultURL 是官方默认地址，界面可展示或一键恢复。
	DefaultURL string `json:"defaultUrl"`
	// Custom 表示用户显式设置了自定义地址。
	Custom bool `json:"custom"`
	// Off 表示用户关闭了远程商店（只用内置与本地包）。
	Off bool `json:"off"`
	// AppVersion 是本机客户端版本，minAppVersion 据此判断。
	AppVersion string `json:"appVersion"`
	// SignatureEnforced 表示当前客户端是否强制校验清单签名。
	SignatureEnforced bool `json:"signatureEnforced"`
}

// InstalledPackDTO 是已安装规则包展示用的一条记录。
type InstalledPackDTO struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Version     string   `json:"version"`
	Description string   `json:"description,omitempty"`
	Author      string   `json:"author,omitempty"`
	Source      string   `json:"source,omitempty"`
	InstalledAt string   `json:"installedAt"`
	Enabled     bool     `json:"enabled"`
	RuleCount   int      `json:"ruleCount"`
	Tags        []string `json:"tags,omitempty"`
	Verified    bool     `json:"verified"`
	// Revoked 表示当前清单已撤回该包，建议停用或卸载。
	Revoked bool `json:"revoked"`
}

// RulePackRuleDTO 是规则包预览里的一条规则摘要。
type RulePackRuleDTO struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Risk      string   `json:"risk"`
	Category  string   `json:"category,omitempty"`
	Platforms []string `json:"platforms,omitempty"`
	// Paths 是规则声明的路径本身（可能含 ~ 与占位符），供用户审阅。
	Paths []string `json:"paths,omitempty"`
	// Targets 是解析到本机后的绝对路径，仅列已存在于本机的。
	Targets []string `json:"targets,omitempty"`
	// MeasuredBytes 是 Targets 合计大小；测量失败时为 0。
	MeasuredBytes int64 `json:"measuredBytes"`
	// Discover 为真表示该规则靠标记文件在目录下查找，Targets 为空属正常。
	Discover bool `json:"discover"`
}

// RulePackPreviewDTO 是安装/更新前给用户的预览：装什么、写到哪里、多大。
type RulePackPreviewDTO struct {
	Pack     RemotePackDTO     `json:"pack"`
	Manifest RulePackManifest  `json:"manifest"`
	Rules    []RulePackRuleDTO `json:"rules"`
	// Conflicts 是与内置规则或本机自定义规则同 ID 的规则（默认不会覆盖）。
	Conflicts []string `json:"conflicts,omitempty"`
	// UnknownPaths 是无法解析或不在用户目录下的目标（这些不会被测量）。
	UnknownPaths []string `json:"unknownPaths,omitempty"`
	// TotalBytes 是本机已存在的目标合计大小。
	TotalBytes int64 `json:"totalBytes"`
	// WouldEnable 表示安装后是否直接启用（官方包为真，第三方包为假）。
	WouldEnable bool `json:"wouldEnable"`
	// Verified 与清单条目一致，便于界面显示信任等级。
	Verified bool `json:"verified"`
}

// RuleStoreService 暴露给前端的规则商店服务。
type RuleStoreService struct {
	Settings *SettingsService
	mu       sync.Mutex
	// httpDo 仅供测试注入（httptest）。不改变生产路径。
	httpDo func(*http.Client, *http.Request) (*http.Response, error)
	// signer 可覆盖清单验签实现，测试用；nil 时使用内置公钥。
	signer catalogSigner
}

func ruleStoreRoot() string { return filepath.Join(homeDir(), ".cachepal", "rule-packs") }

func rulePackDir(id string) string { return filepath.Join(ruleStoreRoot(), id) }

func rulePackLedgerPath() string { return filepath.Join(ruleStoreRoot(), "index.json") }

func ruleStoreCachePath() string {
	return filepath.Join(homeDir(), ".cachepal", "rule-store", "catalog.json")
}

func (s *RuleStoreService) do(req *http.Request) (*http.Response, error) {
	if s.httpDo != nil {
		return s.httpDo(ruleStoreClient, req)
	}
	return ruleStoreClient.Do(req)
}

// ruleStoreAllowHTTP 允许 http 的唯二场景：本机回环地址（端到端测试与私有
// 部署）以及编译期打开了开发调试开关（-X ...services.ruleStoreDevMode=1，
// 测试脚本用 -dev 启动时设置）。公网地址一律强制 HTTPS。
//
// 回环判定只认字面地址与 net.ParseIP 判断，不做 DNS 解析，避免域名伪装。
func ruleStoreAllowHTTP(u *url.URL) bool {
	if u == nil || u.Scheme != "http" {
		return false
	}
	if ruleStoreDevMode == "1" {
		return true
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if host == "localhost" {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback()
	}
	return false
}

// ruleStoreNormalizeSetting 把设置值归一化为「off / 默认 / 自定义地址」。
//   - 空串、default、~  → 官方默认地址
//   - off、none、关闭、~off → 关闭远程商店
//
// 返回 (url, off)。
func ruleStoreNormalizeSetting(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", ruleStoreDefaultURLKey, "~", "内置":
		return defaultRuleStoreURL, false
	case "off", "none", "disable", "disabled", "关闭", "~off":
		return "", true
	}
	return strings.TrimSpace(raw), false
}

// storeURL 返回当前清单地址；关闭远程商店时返回空串。
func (s *RuleStoreService) storeURL() string {
	if s == nil || s.Settings == nil {
		return defaultRuleStoreURL
	}
	u, _ := ruleStoreNormalizeSetting(s.Settings.LoadSettings().RuleStoreURL)
	return u
}

// ruleStoreValidateURL 校验清单地址：必须是 http(s)，http 只允许回环地址。
// 以 / 结尾的地址视为「仓库目录模式」，自动拼接 registry.json。
func ruleStoreValidateURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if strings.HasSuffix(raw, "/") {
		raw += "registry.json"
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", errors.New("规则商店地址必须是 http(s) URL")
	}
	switch {
	case u.Scheme == "https":
		return raw, nil
	case ruleStoreAllowHTTP(u):
		return raw, nil
	case u.Scheme == "http":
		return "", errors.New("规则商店地址必须使用 HTTPS（本机回环地址除外）")
	}
	return "", errors.New("规则商店地址必须是 http(s) URL")
}

// appVersionForRules 返回用于 minAppVersion 判断的版本号；开发构建返回空串，
// 空串时不启用版本门槛（否则开发构建永远装不上任何带门槛的包）。
func appVersionForRules() string { return ruleStoreAppVersion() }

func readRulePackLedger() RulePackLedger {
	var led RulePackLedger
	b, err := os.ReadFile(rulePackLedgerPath())
	if err == nil && json.Unmarshal(b, &led) == nil && led.Version >= 1 {
		return led
	}
	return RulePackLedger{Version: 1}
}

func writeRulePackLedger(led RulePackLedger) error {
	path := rulePackLedgerPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	led.Version = 1
	sort.Slice(led.Packs, func(i, j int) bool { return led.Packs[i].ID < led.Packs[j].ID })
	b, err := json.MarshalIndent(led, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func parseRuleCatalog(b []byte) (RuleCatalog, error) {
	var cat RuleCatalog
	if err := json.Unmarshal(b, &cat); err != nil {
		return RuleCatalog{}, fmt.Errorf("解析清单失败: %w", err)
	}
	if cat.Version < 1 {
		return RuleCatalog{}, errors.New("清单版本无效")
	}
	seen := map[string]bool{}
	out := cat.Packs[:0]
	for _, p := range cat.Packs {
		p.ID = strings.TrimSpace(p.ID)
		if !rulePackIDRe.MatchString(p.ID) || seen[p.ID] {
			continue
		}
		if p.Name == "" {
			p.Name = p.ID
		}
		p.SHA256 = strings.ToLower(strings.TrimSpace(p.SHA256))
		seen[p.ID] = true
		out = append(out, p)
	}
	cat.Packs = out
	revoked := cat.Revoked[:0]
	for _, id := range cat.Revoked {
		if id = strings.TrimSpace(id); rulePackIDRe.MatchString(id) {
			revoked = append(revoked, id)
		}
	}
	cat.Revoked = revoked
	return cat, nil
}

type cachedRuleCatalog struct {
	FetchedAt string      `json:"fetchedAt"`
	Source    string      `json:"source,omitempty"` // 拉取来源；切换地址后旧缓存不复用
	Catalog   RuleCatalog `json:"catalog"`
}

// fetchRuleCatalog 返回清单缓存与拉取时的来源；缓存损坏时返回 nil。
func fetchRuleCatalog() *cachedRuleCatalog {
	b, err := os.ReadFile(ruleStoreCachePath())
	if err != nil {
		return nil
	}
	var c cachedRuleCatalog
	if json.Unmarshal(b, &c) != nil || c.Catalog.Version < 1 {
		return nil
	}
	return &c
}

func saveCachedCatalog(c cachedRuleCatalog) {
	path := ruleStoreCachePath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	b, err := json.Marshal(c)
	if err != nil {
		return
	}
	tmp := path + ".tmp"
	if os.WriteFile(tmp, b, 0o644) == nil {
		_ = os.Rename(tmp, path)
	}
}

func catalogRevokedSet(cat RuleCatalog) map[string]bool {
	if len(cat.Revoked) == 0 {
		return nil
	}
	out := make(map[string]bool, len(cat.Revoked))
	for _, id := range cat.Revoked {
		out[id] = true
	}
	return out
}

// packBlockReason 判断本机能否安装/更新某个包；空串表示可以。
//   - 已被清单撤回 → 不再安装或更新（已安装的仍可停用/卸载）；
//   - minAppVersion 高于本机版本 → 拒绝，避免旧客户端静默忽略新字段；
//   - platforms 不含本机系统 → 拒绝，避免装了也用不上。
func packBlockReason(p RuleCatalogEntry, revoked bool) string {
	if revoked {
		return "该规则包已从商店撤回"
	}
	if min := strings.TrimSpace(p.MinAppVersion); min != "" {
		if cur := appVersionForRules(); cur != "" && compareRuleVersion(cur, min) < 0 {
			return fmt.Sprintf("需要 CachePal %s 或更高版本（当前 %s）", min, cur)
		}
	}
	if len(p.Platforms) > 0 {
		cur := runtime.GOOS
		ok := false
		for _, pl := range p.Platforms {
			if strings.EqualFold(strings.TrimSpace(pl), cur) {
				ok = true
				break
			}
		}
		if !ok {
			return fmt.Sprintf("该规则包不适用于本机系统（%s）", cur)
		}
	}
	return ""
}

func mergeCatalogDTOs(cat RuleCatalog, led RulePackLedger) []RemotePackDTO {
	installed := make(map[string]InstalledRulePack, len(led.Packs))
	for _, p := range led.Packs {
		installed[p.ID] = p
	}
	revoked := catalogRevokedSet(cat)
	out := make([]RemotePackDTO, 0, len(cat.Packs))
	for _, p := range cat.Packs {
		dto := RemotePackDTO{
			ID: p.ID, Name: p.Name, Version: p.Version, Description: p.Description,
			Author: p.Author, Homepage: p.Homepage, RuleCount: p.RuleCount,
			Category: p.Category, Tags: p.Tags, Platforms: p.Platforms,
			Verified: p.Verified, Warnings: p.Warnings,
			Revoked: revoked[p.ID],
			Blocked: packBlockReason(p, revoked[p.ID]),
		}
		if ip, ok := installed[p.ID]; ok {
			dto.Installed = true
			dto.InstalledVersion = ip.Version
			dto.Enabled = ip.Enabled
			dto.UpdateAvailable = compareRuleVersion(ip.Version, p.Version) < 0
		}
		out = append(out, dto)
	}
	return out
}

// compareRuleVersion 比较 a/b 的点分数字版本；非数字段退化为字符串比较。
// a < b 返回 -1，相等返回 0，a > b 返回 1。
func compareRuleVersion(a, b string) int {
	as := strings.Split(strings.TrimPrefix(strings.TrimSpace(a), "v"), ".")
	bs := strings.Split(strings.TrimPrefix(strings.TrimSpace(b), "v"), ".")
	for i := 0; i < len(as) || i < len(bs); i++ {
		x, y := "0", "0"
		if i < len(as) && as[i] != "" {
			x = as[i]
		}
		if i < len(bs) && bs[i] != "" {
			y = bs[i]
		}
		if x == y {
			continue
		}
		xn, xerr := parseIntComponent(x)
		yn, yerr := parseIntComponent(y)
		if xerr == nil && yerr == nil {
			if xn < yn {
				return -1
			}
			return 1
		}
		if x < y {
			return -1
		}
		return 1
	}
	return 0
}

func parseIntComponent(s string) (int, error) {
	var n int
	if s == "" {
		return 0, errors.New("empty")
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, errors.New("not a number")
		}
		n = n*10 + int(c-'0')
	}
	return n, nil
}

// ListRemotePacks 返回远程清单与本机安装状态。
//
// 数据来源顺序：6 小时内的缓存 → 当前清单地址 → 上次成功缓存 → 内置空清单。
// 关闭远程商店（RuleStoreURL 设为 off）时只用内置清单，不发网络请求。
func (s *RuleStoreService) ListRemotePacks() ([]RemotePackDTO, error) {
	cat, err := s.loadCatalog(false)
	if err != nil {
		return nil, err
	}
	return mergeCatalogDTOs(cat, readRulePackLedger()), nil
}

// RefreshRemotePacks 忽略缓存时间重新拉取清单。
func (s *RuleStoreService) RefreshRemotePacks() ([]RemotePackDTO, error) {
	cat, err := s.loadCatalog(true)
	if err != nil {
		return nil, err
	}
	return mergeCatalogDTOs(cat, readRulePackLedger()), nil
}

// StoreStatus 返回商店数据源状态，供界面展示与「恢复官方源」。
func (s *RuleStoreService) StoreStatus() RuleStoreStatusDTO {
	raw := ""
	if s != nil && s.Settings != nil {
		raw = s.Settings.LoadSettings().RuleStoreURL
	}
	u, off := ruleStoreNormalizeSetting(raw)
	dto := RuleStoreStatusDTO{
		DefaultURL:        defaultRuleStoreURL,
		Custom:            !off && !strings.EqualFold(strings.TrimSpace(raw), "") && !strings.EqualFold(strings.TrimSpace(raw), ruleStoreDefaultURLKey),
		Off:               off,
		AppVersion:        appVersionForRules(),
		SignatureEnforced: catalogSignatureEnforced(),
	}
	if !off {
		dto.URL = u
	}
	return dto
}

func (s *RuleStoreService) loadCatalog(force bool) (RuleCatalog, error) {
	u := s.storeURL()
	if u == "" {
		// 远程商店已关闭：不读缓存，避免「关了还显示旧列表」。
		return parseRuleCatalog(builtinRuleCatalog)
	}
	u, err := ruleStoreValidateURL(u)
	if err != nil {
		return fallbackCatalog(u, err.Error())
	}
	if c := fetchRuleCatalog(); c != nil && c.Source == u {
		if !force {
			if t, e := time.Parse(time.RFC3339, c.FetchedAt); e == nil && time.Since(t) < ruleStoreTTL {
				return c.Catalog, nil
			}
		}
		// 缓存来源一致时保留给 fallbackCatalog 兜底。
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return fallbackCatalog(u, "清单地址无效")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "CachePal")
	res, err := s.do(req)
	if err != nil {
		return fallbackCatalog(u, "无法连接规则商店")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fallbackCatalog(u, fmt.Sprintf("清单请求失败: HTTP %d", res.StatusCode))
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, ruleStoreMaxList+1))
	if err != nil || len(b) > ruleStoreMaxList {
		return fallbackCatalog(u, "清单过大或读取失败")
	}
	cat, err := parseRuleCatalog(b)
	if err != nil {
		return fallbackCatalog(u, err.Error())
	}
	// 清单带签名时强制验签；签名无效等同于拉取失败，绝不落盘。
	// 测试注入 s.signer 时走可注入路径，生产走带来源策略的默认验签器。
	if s.signer != nil {
		if err := verifyCatalogSignature(b, s.signer); err != nil {
			return fallbackCatalog(u, err.Error())
		}
	} else if err := verifyCatalogSignatureFor(b, u); err != nil {
		return fallbackCatalog(u, err.Error())
	}
	saveCachedCatalog(cachedRuleCatalog{
		FetchedAt: time.Now().UTC().Format(time.RFC3339),
		Source:    u,
		Catalog:   cat,
	})
	return cat, nil
}

// fallbackCatalog 在网络或验签失败时回退：同来源缓存 → 内置清单。
// 返回的 error 只用于界面提示，调用方仍拿到可展示的清单。
func fallbackCatalog(source, reason string) (RuleCatalog, error) {
	if source != "" {
		if c := fetchRuleCatalog(); c != nil && c.Source == source {
			return c.Catalog, nil
		}
	}
	cat, _ := parseRuleCatalog(builtinRuleCatalog)
	if reason != "" {
		return cat, fmt.Errorf("%s；当前显示内置清单", reason)
	}
	return cat, nil
}

// lookupCatalogEntry 从清单中取一条规则包记录。
func lookupCatalogEntry(cat RuleCatalog, id string) (RuleCatalogEntry, bool) {
	for _, p := range cat.Packs {
		if p.ID == id {
			return p, true
		}
	}
	return RuleCatalogEntry{}, false
}

// ChooseRulePackFile 弹出系统文件选择框，返回本地规则包路径；取消时返回空串。
func (s *RuleStoreService) ChooseRulePackFile() string {
	cp := application.Get()
	if cp == nil {
		return ""
	}
	path, err := cp.Dialog.OpenFile().
		CanChooseFiles(true).
		CanChooseDirectories(false).
		AddFilter("ZIP 文件", "*.zip").
		PromptForSingleSelection()
	if err != nil {
		return ""
	}
	return path
}

// InstallLocalRulePack 从本地 zip 安装规则包。返回空串表示成功。
// 本地包不经过清单，因此没有来源声明，安装后一律停用，由用户确认后启用。
func (s *RuleStoreService) InstallLocalRulePack(path string) string {
	return errString(s.installPackFromFile(path, "local", "", RuleCatalogEntry{}))
}

// DownloadAndInstallRulePack 按清单 id 下载并安装规则包。返回空串表示成功。
func (s *RuleStoreService) DownloadAndInstallRulePack(id string) string {
	if msg := s.installRemotePack(id); msg != "" {
		return msg
	}
	return ""
}

// PreviewRulePack 下载、校验并解析规则包，但不安装：返回包内规则与在本机
// 实际会命中的路径与体积，供安装确认弹窗展示。临时文件在返回前删除。
func (s *RuleStoreService) PreviewRulePack(id string) (RulePackPreviewDTO, error) {
	entry, tmpPath, err := s.stageRemotePack(strings.TrimSpace(id))
	if err != nil {
		return RulePackPreviewDTO{}, err
	}
	defer os.Remove(tmpPath)
	parsed, err := readRulePack(tmpPath)
	if err != nil {
		return RulePackPreviewDTO{}, err
	}
	if parsed.Manifest.ID != entry.ID {
		return RulePackPreviewDTO{}, fmt.Errorf("规则包 ID 与清单不一致：清单为 %q，包内为 %q", entry.ID, parsed.Manifest.ID)
	}
	out := RulePackPreviewDTO{
		Manifest:    parsed.Manifest,
		Verified:    entry.Verified,
		WouldEnable: entry.Verified && rulePackEnabledByDefault,
	}
	installed := readRulePackLedger()
	for _, dto := range mergeCatalogDTOs(RuleCatalog{Packs: []RuleCatalogEntry{entry}}, installed) {
		out.Pack = dto
	}
	out.Rules, out.Conflicts, out.UnknownPaths, out.TotalBytes = describePackRules(parsed.Registry)
	return out, nil
}

// installRemotePack 按清单下载并安装，全程在锁外做网络与解析，最后再串行写盘。
func (s *RuleStoreService) installRemotePack(id string) string {
	entry, tmpPath, err := s.stageRemotePack(id)
	if err != nil {
		return err.Error()
	}
	defer os.Remove(tmpPath)
	return errString(s.installPackFromFile(tmpPath, "remote", entry.SHA256, entry))
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// stageRemotePack 校验清单条目、下载规则包到临时文件并核对 sha256。
// 返回的临时文件由调用方负责删除。
func (s *RuleStoreService) stageRemotePack(id string) (RuleCatalogEntry, string, error) {
	if !rulePackIDRe.MatchString(id) {
		return RuleCatalogEntry{}, "", errors.New("规则包 ID 无效")
	}
	cat, err := s.loadCatalog(false)
	if err != nil {
		return RuleCatalogEntry{}, "", err
	}
	entry, ok := lookupCatalogEntry(cat, id)
	if !ok {
		return RuleCatalogEntry{}, "", errors.New("清单中没有该规则包")
	}
	if reason := packBlockReason(entry, catalogRevokedSet(cat)[entry.ID]); reason != "" {
		return RuleCatalogEntry{}, "", errors.New(reason)
	}
	if entry.URL == "" {
		return RuleCatalogEntry{}, "", errors.New("规则包缺少下载地址")
	}
	if err := validateHTTPURL(entry.URL); err != nil {
		return RuleCatalogEntry{}, "", err
	}
	// 硬约束：缺少校验值一律拒绝，不允许「无校验值」的降级。
	if !validSHA256Hex(entry.SHA256) {
		return RuleCatalogEntry{}, "", errors.New("清单缺少有效的 sha256，拒绝安装")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, entry.URL, nil)
	if err != nil {
		return RuleCatalogEntry{}, "", err
	}
	req.Header.Set("User-Agent", "CachePal")
	res, err := s.do(req)
	if err != nil {
		return RuleCatalogEntry{}, "", fmt.Errorf("下载失败: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return RuleCatalogEntry{}, "", fmt.Errorf("下载失败: HTTP %d", res.StatusCode)
	}
	tmp, err := os.CreateTemp("", "cachepal-rulepack-*.zip")
	if err != nil {
		return RuleCatalogEntry{}, "", err
	}
	tmpPath := tmp.Name()
	n, err := io.Copy(tmp, io.LimitReader(res.Body, ruleStoreMaxPack+1))
	closeErr := tmp.Close()
	if err != nil || closeErr != nil {
		os.Remove(tmpPath)
		return RuleCatalogEntry{}, "", errors.New("写入规则包失败")
	}
	if n > ruleStoreMaxPack {
		os.Remove(tmpPath)
		return RuleCatalogEntry{}, "", errors.New("规则包过大")
	}
	sum, err := rulePackHashFile(tmpPath)
	if err != nil {
		os.Remove(tmpPath)
		return RuleCatalogEntry{}, "", err
	}
	if !strings.EqualFold(sum, entry.SHA256) {
		os.Remove(tmpPath)
		return RuleCatalogEntry{}, "", errors.New("sha256 校验失败，拒绝安装")
	}
	return entry, tmpPath, nil
}

func validSHA256Hex(s string) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	if len(s) != 64 {
		return false
	}
	for _, r := range s {
		if !strings.ContainsRune("0123456789abcdef", r) {
			return false
		}
	}
	return true
}

// validateHTTPURL 校验规则包下载地址：http 只允许本机回环地址。
func validateHTTPURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return errors.New("规则包地址必须是 http(s) URL")
	}
	if u.Scheme == "https" || ruleStoreAllowHTTP(u) {
		return nil
	}
	if u.Scheme == "http" {
		return errors.New("规则包地址必须使用 HTTPS（本机回环地址除外）")
	}
	return errors.New("规则包地址必须是 http(s) URL")
}

func rulePackHashFile(path string) (string, error) {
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

// readRulePack 解压并校验规则包：路径白名单、禁止软链、manifest、逐文件
// TOML 解析、禁止 command、Registry 校验。不写盘，供安装与预览共用。
func readRulePack(path string) (parsedRulePack, error) {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return parsedRulePack{}, fmt.Errorf("打开规则包失败: %w", err)
	}
	defer zr.Close()

	// 只保留 manifest 与规则文件本身；目录条目长度合法但不在白名单内。
	files := make(map[string][]byte)
	for _, f := range zr.File {
		name := strings.ReplaceAll(f.Name, "\\", "/")
		clean := filepath.ToSlash(filepath.Clean(name))
		if clean == "." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") || strings.Contains(clean, ":") {
			return parsedRulePack{}, fmt.Errorf("规则包含非法路径: %q", f.Name)
		}
		if f.Mode()&os.ModeSymlink != 0 {
			return parsedRulePack{}, fmt.Errorf("规则包含符号链接: %q", f.Name)
		}
		if clean == "manifest.json" {
			if f.UncompressedSize64 > ruleStoreMaxEntry {
				return parsedRulePack{}, errors.New("manifest.json 过大")
			}
		} else {
			base := filepath.Base(clean)
			dir := filepath.Dir(clean)
			if !ruleFileRe.MatchString(base) || (dir != "." && dir != "rules") {
				return parsedRulePack{}, fmt.Errorf("规则包含非规则文件: %q", f.Name)
			}
		}
		if len(files) >= ruleStoreMaxFiles {
			return parsedRulePack{}, errors.New("规则包文件数过多")
		}
		rc, err := f.Open()
		if err != nil {
			return parsedRulePack{}, err
		}
		b, err := io.ReadAll(io.LimitReader(rc, ruleStoreMaxEntry+1))
		_ = rc.Close()
		if err != nil {
			return parsedRulePack{}, err
		}
		if len(b) > ruleStoreMaxEntry {
			return parsedRulePack{}, fmt.Errorf("规则包文件过大: %q", f.Name)
		}
		files[clean] = b
	}
	mb, ok := files["manifest.json"]
	if !ok {
		return parsedRulePack{}, errors.New("规则包缺少 manifest.json")
	}
	var mf RulePackManifest
	if err := json.Unmarshal(mb, &mf); err != nil {
		return parsedRulePack{}, fmt.Errorf("解析 manifest.json 失败: %w", err)
	}
	mf.ID = strings.TrimSpace(mf.ID)
	if !rulePackIDRe.MatchString(mf.ID) {
		return parsedRulePack{}, errors.New("规则包 ID 无效")
	}
	mf.Version = strings.TrimSpace(strings.TrimPrefix(mf.Version, "v"))
	if mf.Name == "" {
		mf.Name = mf.ID
	}
	if mf.Version == "" {
		return parsedRulePack{}, errors.New("规则包缺少 version")
	}
	var reg rule.Registry
	reg.Version = 1
	rules := make(map[string][]byte, len(files))
	for name, b := range files {
		if name == "manifest.json" {
			continue
		}
		// 与自定义规则目录同一条解析+补默认值路径，避免两处语义漂移。
		partial, err := rule.Normalize(b)
		if err != nil {
			return parsedRulePack{}, fmt.Errorf("解析 %s 失败: %w", name, err)
		}
		for i := range partial.Rules {
			if len(partial.Rules[i].Command) > 0 {
				return parsedRulePack{}, fmt.Errorf("远程规则禁止使用 command: %s", partial.Rules[i].ID)
			}
		}
		reg.Rules = append(reg.Rules, partial.Rules...)
		rules[name] = b
	}
	if len(reg.Rules) == 0 {
		return parsedRulePack{}, errors.New("规则包内没有规则")
	}
	if errs := reg.Validate(); len(errs) > 0 {
		return parsedRulePack{}, fmt.Errorf("规则包校验失败: %s", errs[0].Error())
	}
	sort.Slice(reg.Rules, func(i, j int) bool { return reg.Rules[i].ID < reg.Rules[j].ID })
	return parsedRulePack{Manifest: mf, Files: rules, Registry: reg}, nil
}

// parsedRulePack 是校验通过的规则包内容。
type parsedRulePack struct {
	Manifest RulePackManifest
	Files    map[string][]byte // 键为 zip 内相对路径（不含 manifest.json）
	Registry rule.Registry
}

// installPackFromFile 校验 zip 并安装到 rule-packs/<id>。
//
// entry 非零值时表示来自远程清单：包内 manifest.id 必须与清单 id 一致，
// 否则拒绝（否则清单条目 A 可以装成 B，台账里出现清单上不存在的包）。
// verified 决定安装后是否启用：官方包启用，第三方与本地包先停用。
func (s *RuleStoreService) installPackFromFile(path, source, expectedSHA string, entry RuleCatalogEntry) error {
	if expectedSHA != "" {
		sum, err := rulePackHashFile(path)
		if err != nil {
			return err
		}
		if !strings.EqualFold(sum, expectedSHA) {
			return errors.New("sha256 校验失败")
		}
	}
	parsed, err := readRulePack(path)
	if err != nil {
		return err
	}
	if entry.ID != "" && parsed.Manifest.ID != entry.ID {
		return fmt.Errorf("规则包 ID 与清单不一致：清单为 %q，包内为 %q", entry.ID, parsed.Manifest.ID)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	sum, err := rulePackHashFile(path)
	if err != nil {
		return err
	}
	// 安装落盘时也做 SHA-256 自校验，防止临时文件在解压与写入之间被替换。
	if expectedSHA != "" && !strings.EqualFold(sum, expectedSHA) {
		return errors.New("sha256 校验失败")
	}

	led := readRulePackLedger()
	prev, hadPrev := findInstalledRulePack(led, parsed.Manifest.ID)
	target := rulePackDir(parsed.Manifest.ID)
	stage := target + ".stage"
	backup := target + ".old"
	_ = os.RemoveAll(stage)
	_ = os.RemoveAll(backup)
	if err := os.MkdirAll(stage, 0o755); err != nil {
		return err
	}
	cleanup := func() { _ = os.RemoveAll(stage) }
	for name, b := range parsed.Files {
		out := filepath.Join(stage, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			cleanup()
			return err
		}
		if err := os.WriteFile(out, b, 0o644); err != nil {
			cleanup()
			return err
		}
	}
	mb2, _ := json.MarshalIndent(parsed.Manifest, "", "  ")
	if err := os.WriteFile(filepath.Join(stage, "manifest.json"), mb2, 0o644); err != nil {
		cleanup()
		return err
	}
	// 两段替换：旧版先改名为 .old，新目录就位后再删；rename 之间崩溃时
	// 旧版本仍完整躺在 .old，下次安装会清理，不会出现「两者都不在」。
	if hadPrev {
		if err := os.Rename(target, backup); err != nil {
			cleanup()
			return err
		}
	}
	if err := os.Rename(stage, target); err != nil {
		if hadPrev {
			_ = os.Rename(backup, target)
		}
		cleanup()
		return err
	}
	if hadPrev {
		_ = os.RemoveAll(backup)
	}

	installed := InstalledRulePack{
		ID: parsed.Manifest.ID, Name: parsed.Manifest.Name, Version: parsed.Manifest.Version,
		Description: parsed.Manifest.Description, Author: parsed.Manifest.Author,
		SHA256: sum, Source: source, Verified: entry.Verified,
		InstalledAt: time.Now().UTC().Format(time.RFC3339),
		Enabled:     hadPrev && prev.Enabled,
	}
	if !hadPrev {
		// 官方包（清单标记 verified）直接启用；第三方与本地导入默认停用，
		// 用户审阅预览后显式启用——第三方数据不该默认进入扫描。
		installed.Enabled = entry.Verified && rulePackEnabledByDefault
	}
	removeInstalledRulePack(&led, installed.ID)
	led.Packs = append(led.Packs, installed)
	if err := writeRulePackLedger(led); err != nil {
		return err
	}
	invalidateRulePackCache()
	return nil
}

func findInstalledRulePack(led RulePackLedger, id string) (InstalledRulePack, bool) {
	for _, p := range led.Packs {
		if p.ID == id {
			return p, true
		}
	}
	return InstalledRulePack{}, false
}

func removeInstalledRulePack(led *RulePackLedger, id string) {
	out := led.Packs[:0]
	for _, p := range led.Packs {
		if p.ID != id {
			out = append(out, p)
		}
	}
	led.Packs = out
}

// UninstallRulePack 移除已安装规则包及其台账记录。
func (s *RuleStoreService) UninstallRulePack(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	id = strings.TrimSpace(id)
	if !rulePackIDRe.MatchString(id) {
		return "规则包 ID 无效"
	}
	led := readRulePackLedger()
	if _, ok := findInstalledRulePack(led, id); !ok {
		return "规则包未安装"
	}
	if err := os.RemoveAll(rulePackDir(id)); err != nil {
		return err.Error()
	}
	removeInstalledRulePack(&led, id)
	if err := writeRulePackLedger(led); err != nil {
		return err.Error()
	}
	invalidateRulePackCache()
	return ""
}

// SetRulePackEnabled 启用或停用规则包，不改变包内文件。
func (s *RuleStoreService) SetRulePackEnabled(id string, enabled bool) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	id = strings.TrimSpace(id)
	led := readRulePackLedger()
	for i := range led.Packs {
		if led.Packs[i].ID == id {
			led.Packs[i].Enabled = enabled
			if err := writeRulePackLedger(led); err != nil {
				return err.Error()
			}
			invalidateRulePackCache()
			return ""
		}
	}
	return "规则包未安装"
}

// ListInstalledRulePacks 返回本机已安装的规则包。
func (s *RuleStoreService) ListInstalledRulePacks() []InstalledPackDTO {
	led := readRulePackLedger()
	revoked := map[string]bool{}
	if cat, err := s.loadCatalog(false); err == nil {
		revoked = catalogRevokedSet(cat)
	}
	out := make([]InstalledPackDTO, 0, len(led.Packs))
	for _, p := range led.Packs {
		out = append(out, InstalledPackDTO{
			ID: p.ID, Name: p.Name, Version: p.Version, Description: p.Description,
			Author: p.Author, Source: p.Source, InstalledAt: p.InstalledAt,
			Enabled: p.Enabled, RuleCount: countPackRules(p.ID),
			Verified: p.Verified, Revoked: revoked[p.ID],
		})
	}
	return out
}

func countPackRules(id string) int {
	dir := filepath.Join(rulePackDir(id), "rules")
	entries, err := os.ReadDir(dir)
	if err != nil {
		entries, _ = os.ReadDir(rulePackDir(id))
	}
	n := 0
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".toml") {
			n++
		}
	}
	return n
}

// rulePackRegistryCache 缓存已启用规则包的合并结果。
//
// rule.LoadFile 已按 (size, mtime) 缓存单文件解析，但 loadRegistry() 每次扫描
// 都会把每个启用的包再走一遍 WalkDir + 试读 + command 检查。这里按
// 「台账指纹（id/version/enabled/sha256 + 包目录 mtime）+ 所有规则文件的
// (路径, size, mtime)」缓存最终结果，台账变化或文件被改写时自动失效。
var rulePackRegistryCache = struct {
	sync.Mutex
	key      string
	reg      *rule.Registry
	warnings []string
}{}

// invalidateRulePackCache 在安装/卸载/启停后主动失效缓存。
func invalidateRulePackCache() {
	rulePackRegistryCache.Lock()
	rulePackRegistryCache.key = ""
	rulePackRegistryCache.reg = nil
	rulePackRegistryCache.warnings = nil
	rulePackRegistryCache.Unlock()
}

// enabledPackRegistry 载入所有已启用规则包，返回合并后的 Registry。
// 载入时再次校验并禁止 command，防止安装后的文件被手工篡改。
// 返回的是缓存副本，调用方可自由修改。
func enabledPackRegistry() (*rule.Registry, []string) {
	led := readRulePackLedger()
	key, paths := rulePackRegistryKey(led)

	rulePackRegistryCache.Lock()
	if rulePackRegistryCache.key == key && rulePackRegistryCache.reg != nil {
		reg := cloneRuleRegistry(rulePackRegistryCache.reg)
		warnings := append([]string(nil), rulePackRegistryCache.warnings...)
		rulePackRegistryCache.Unlock()
		return reg, warnings
	}
	rulePackRegistryCache.Unlock()

	reg := &rule.Registry{Version: 1}
	var warnings []string
	for _, p := range led.Packs {
		if !p.Enabled {
			continue
		}
		files := paths[p.ID]
		if len(files) == 0 {
			warnings = append(warnings, "规则包 "+p.ID+" 无法读取")
			continue
		}
		var partial rule.Registry
		bad := false
		for _, path := range files {
			one, err := rule.LoadFile(path)
			if err != nil {
				bad = true
				break
			}
			for i := range one.Rules {
				if len(one.Rules[i].Command) > 0 {
					bad = true
					break
				}
			}
			if bad {
				break
			}
			partial.Rules = append(partial.Rules, one.Rules...)
		}
		if bad || len(partial.Rules) == 0 {
			warnings = append(warnings, "规则包 "+p.ID+" 已跳过（内容校验失败）")
			continue
		}
		reg.Rules = append(reg.Rules, partial.Rules...)
	}

	rulePackRegistryCache.Lock()
	rulePackRegistryCache.key = key
	rulePackRegistryCache.reg = cloneRuleRegistry(reg)
	rulePackRegistryCache.warnings = append([]string(nil), warnings...)
	rulePackRegistryCache.Unlock()
	return reg, warnings
}

// rulePackRegistryKey 计算台账与所有已启用包文件的指纹，并顺带列出待加载文件。
// 只看启用的包：停用的包增删不会让缓存失效，但启停本身改变了台账指纹。
func rulePackRegistryKey(led RulePackLedger) (string, map[string][]string) {
	var b strings.Builder
	paths := make(map[string][]string, len(led.Packs))
	for _, p := range led.Packs {
		if !p.Enabled {
			continue
		}
		fmt.Fprintf(&b, "%s|%s|%s|%s;", p.ID, p.Version, p.SHA256, p.InstalledAt)
		var files []string
		_ = filepath.WalkDir(rulePackDir(p.ID), func(path string, e os.DirEntry, err error) error {
			if err != nil || e.IsDir() || !strings.HasSuffix(e.Name(), ".toml") {
				return nil
			}
			files = append(files, path)
			return nil
		})
		sort.Strings(files)
		paths[p.ID] = files
		for _, f := range files {
			if info, err := os.Stat(f); err == nil {
				fmt.Fprintf(&b, "%s:%d:%d;", f, info.Size(), info.ModTime().UnixNano())
			}
		}
	}
	return b.String(), paths
}

// cloneRuleRegistry 复制注册表，避免调用方修改污染缓存。规则本身按值复制；
// 其中的规则切片由 rule.LoadFile 每次返回独立副本，这里只需复制切片头。
func cloneRuleRegistry(src *rule.Registry) *rule.Registry {
	if src == nil {
		return nil
	}
	dst := *src
	dst.Rules = append([]rule.Rule(nil), src.Rules...)
	dst.Protected = append([]string(nil), src.Protected...)
	dst.ProtectedPaths = append([]string(nil), src.ProtectedPaths...)
	dst.Generic = append([]rule.GenericCacheRoot(nil), src.Generic...)
	return &dst
}

// isPackRuleID 报告规则 ID 是否来自已启用的规则包，用于列表来源标记。
func isPackRuleID(id string) bool {
	reg, _ := enabledPackRegistry()
	return reg != nil && reg.FindRule(id) != nil
}
