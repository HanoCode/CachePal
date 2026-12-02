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
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/HanoCode/CachePal/internal/core/rule"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// 远程规则商店：清单拉取（内置副本兜底 + 本地缓存）、规则包下载、sha256
// 校验、zip 解压白名单、安装台账与启用/卸载。规则包只含 TOML 数据，不含
// 可执行代码；载入前再次校验并禁止 Command 字段。
//
//go:embed rule_store_catalog.json
var builtinRuleCatalog []byte

const (
	ruleStoreTTL      = 6 * time.Hour
	ruleStoreMaxList  = 1 << 20  // 清单 1 MB
	ruleStoreMaxPack  = 16 << 20 // 规则包 16 MB
	ruleStoreMaxEntry = 1 << 20  // 单文件 1 MB
	ruleStoreMaxFiles = 64
)

var (
	rulePackIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,63}$`)
	ruleFileRe   = regexp.MustCompile(`^[A-Za-z0-9._-]+\.toml$`)
)

// RuleCatalogEntry 是远程清单中的一条规则包记录。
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
}

// RuleCatalog 是远程清单结构。
type RuleCatalog struct {
	Version int                `json:"version"`
	Packs   []RuleCatalogEntry `json:"packs"`
}

// RulePackManifest 是 zip 包内自带的 manifest.json。
type RulePackManifest struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Description string `json:"description,omitempty"`
	Author      string `json:"author,omitempty"`
	RuleCount   int    `json:"ruleCount,omitempty"`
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
}

// RulePackLedger 是安装台账。
type RulePackLedger struct {
	Version int                 `json:"version"`
	Packs   []InstalledRulePack `json:"packs"`
}

// RemotePackDTO 是远程商店列表展示用的一条记录，带本机安装状态。
type RemotePackDTO struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	Version          string `json:"version"`
	Description      string `json:"description"`
	Author           string `json:"author,omitempty"`
	Homepage         string `json:"homepage,omitempty"`
	RuleCount        int    `json:"ruleCount"`
	Installed        bool   `json:"installed"`
	InstalledVersion string `json:"installedVersion,omitempty"`
	Enabled          bool   `json:"enabled"`
	UpdateAvailable  bool   `json:"updateAvailable"`
}

// InstalledPackDTO 是已安装规则包展示用的一条记录。
type InstalledPackDTO struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Description string `json:"description,omitempty"`
	Author      string `json:"author,omitempty"`
	Source      string `json:"source,omitempty"`
	InstalledAt string `json:"installedAt"`
	Enabled     bool   `json:"enabled"`
	RuleCount   int    `json:"ruleCount"`
}

// RuleStoreService 暴露给前端的规则商店服务。
type RuleStoreService struct {
	Settings *SettingsService
	mu       sync.Mutex
	httpDo   func(*http.Client, *http.Request) (*http.Response, error)
}

func ruleStoreRoot() string { return filepath.Join(homeDir(), ".cachepal", "rule-packs") }

func rulePackDir(id string) string { return filepath.Join(ruleStoreRoot(), id) }

func rulePackLedgerPath() string { return filepath.Join(ruleStoreRoot(), "index.json") }

func ruleStoreCachePath() string {
	return filepath.Join(homeDir(), ".cachepal", "rule-store", "catalog.json")
}

func (s *RuleStoreService) do(req *http.Request) (*http.Response, error) {
	if s.httpDo != nil {
		return s.httpDo(http.DefaultClient, req)
	}
	return http.DefaultClient.Do(req)
}

func (s *RuleStoreService) storeURL() string {
	if s == nil || s.Settings == nil {
		return ""
	}
	st := s.Settings.LoadSettings()
	return strings.TrimSpace(st.RuleStoreURL)
}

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
		seen[p.ID] = true
		out = append(out, p)
	}
	cat.Packs = out
	return cat, nil
}

type cachedRuleCatalog struct {
	FetchedAt string      `json:"fetchedAt"`
	Catalog   RuleCatalog `json:"catalog"`
}

// readCachedCatalog 读取上次成功拉取的清单；缓存损坏时返回 nil。
func readCachedCatalog() *cachedRuleCatalog {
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

func mergeCatalogDTOs(cat RuleCatalog, led RulePackLedger) []RemotePackDTO {
	installed := make(map[string]InstalledRulePack, len(led.Packs))
	for _, p := range led.Packs {
		installed[p.ID] = p
	}
	out := make([]RemotePackDTO, 0, len(cat.Packs))
	for _, p := range cat.Packs {
		dto := RemotePackDTO{
			ID: p.ID, Name: p.Name, Version: p.Version, Description: p.Description,
			Author: p.Author, Homepage: p.Homepage, RuleCount: p.RuleCount,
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

// ListRemotePacks 返回远程清单与本机安装状态。清单地址为空时回退本地缓存，
// 再回退内置空清单；网络失败时保留上次成功拉取的缓存。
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

func (s *RuleStoreService) loadCatalog(force bool) (RuleCatalog, error) {
	u := s.storeURL()
	if u == "" {
		if c := readCachedCatalog(); c != nil {
			return c.Catalog, nil
		}
		return parseRuleCatalog(builtinRuleCatalog)
	}
	parsed, err := url.Parse(u)
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" {
		return RuleCatalog{}, errors.New("规则商店地址必须是 http(s) URL")
	}
	if !force {
		if c := readCachedCatalog(); c != nil {
			if t, e := time.Parse(time.RFC3339, c.FetchedAt); e == nil && time.Since(t) < ruleStoreTTL {
				return c.Catalog, nil
			}
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return fallbackCatalog("")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "CachePal")
	res, err := s.do(req)
	if err != nil {
		return fallbackCatalog("")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fallbackCatalog(fmt.Sprintf("清单请求失败: HTTP %d", res.StatusCode))
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, ruleStoreMaxList+1))
	if err != nil || len(b) > ruleStoreMaxList {
		return fallbackCatalog("清单过大或读取失败")
	}
	cat, err := parseRuleCatalog(b)
	if err != nil {
		return fallbackCatalog(err.Error())
	}
	saveCachedCatalog(cachedRuleCatalog{FetchedAt: time.Now().UTC().Format(time.RFC3339), Catalog: cat})
	return cat, nil
}

func fallbackCatalog(reason string) (RuleCatalog, error) {
	if c := readCachedCatalog(); c != nil {
		return c.Catalog, nil
	}
	cat, _ := parseRuleCatalog(builtinRuleCatalog)
	if reason != "" {
		return cat, errors.New(reason + "；当前显示内置清单")
	}
	return cat, nil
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
func (s *RuleStoreService) InstallLocalRulePack(path string) string {
	if err := s.installPackFromFile(path, "local", ""); err != nil {
		return err.Error()
	}
	return ""
}

// DownloadAndInstallRulePack 按清单 id 下载并安装规则包。返回空串表示成功。
func (s *RuleStoreService) DownloadAndInstallRulePack(id string) string {
	id = strings.TrimSpace(id)
	if !rulePackIDRe.MatchString(id) {
		return "规则包 ID 无效"
	}
	cat, err := s.loadCatalog(false)
	if err != nil {
		return err.Error()
	}
	var entry *RuleCatalogEntry
	for i := range cat.Packs {
		if cat.Packs[i].ID == id {
			entry = &cat.Packs[i]
			break
		}
	}
	if entry == nil {
		return "清单中没有该规则包"
	}
	if entry.URL == "" {
		return "规则包缺少下载地址"
	}
	if err := validateHTTPURL(entry.URL); err != nil {
		return err.Error()
	}
	if strings.TrimSpace(entry.SHA256) == "" {
		return "清单缺少 sha256，拒绝安装"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, entry.URL, nil)
	if err != nil {
		return err.Error()
	}
	req.Header.Set("User-Agent", "CachePal")
	res, err := s.do(req)
	if err != nil {
		return "下载失败: " + err.Error()
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Sprintf("下载失败: HTTP %d", res.StatusCode)
	}
	tmp, err := os.CreateTemp("", "cachepal-rulepack-*.zip")
	if err != nil {
		return err.Error()
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	n, err := io.Copy(tmp, io.LimitReader(res.Body, ruleStoreMaxPack+1))
	closeErr := tmp.Close()
	if err != nil || closeErr != nil {
		return "写入规则包失败"
	}
	if n > ruleStoreMaxPack {
		return "规则包过大"
	}
	sum, err := rulePackHashFile(tmpPath)
	if err != nil {
		return err.Error()
	}
	if !strings.EqualFold(sum, strings.TrimSpace(entry.SHA256)) {
		return "sha256 校验失败，拒绝安装"
	}
	if err := s.installPackFromFile(tmpPath, "remote", sum); err != nil {
		return err.Error()
	}
	return ""
}

func validateHTTPURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return errors.New("规则包地址必须是 http(s) URL")
	}
	return nil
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

// installPackFromFile 校验 zip 并安装到 rule-packs/<id>；写入台账前再做一次规则校验。
func (s *RuleStoreService) installPackFromFile(path, source, expectedSHA string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	sum, err := rulePackHashFile(path)
	if err != nil {
		return err
	}
	if expectedSHA != "" && !strings.EqualFold(sum, expectedSHA) {
		return errors.New("sha256 校验失败")
	}
	zr, err := zip.OpenReader(path)
	if err != nil {
		return fmt.Errorf("打开规则包失败: %w", err)
	}
	defer zr.Close()

	files := make(map[string][]byte)
	for _, f := range zr.File {
		name := strings.ReplaceAll(f.Name, "\\", "/")
		clean := filepath.ToSlash(filepath.Clean(name))
		if clean == "." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") || strings.Contains(clean, ":") {
			return fmt.Errorf("规则包含非法路径: %q", f.Name)
		}
		if f.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("规则包含符号链接: %q", f.Name)
		}
		if clean == "manifest.json" {
			if f.UncompressedSize64 > ruleStoreMaxEntry {
				return errors.New("manifest.json 过大")
			}
		} else {
			base := filepath.Base(clean)
			dir := filepath.Dir(clean)
			if !ruleFileRe.MatchString(base) || (dir != "." && dir != "rules") {
				return fmt.Errorf("规则包含非规则文件: %q", f.Name)
			}
		}
		if len(files) >= ruleStoreMaxFiles {
			return errors.New("规则包文件数过多")
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		b, err := io.ReadAll(io.LimitReader(rc, ruleStoreMaxEntry+1))
		_ = rc.Close()
		if err != nil {
			return err
		}
		if len(b) > ruleStoreMaxEntry {
			return fmt.Errorf("规则包文件过大: %q", f.Name)
		}
		files[clean] = b
	}
	mb, ok := files["manifest.json"]
	if !ok {
		return errors.New("规则包缺少 manifest.json")
	}
	var mf RulePackManifest
	if err := json.Unmarshal(mb, &mf); err != nil {
		return fmt.Errorf("解析 manifest.json 失败: %w", err)
	}
	mf.ID = strings.TrimSpace(mf.ID)
	if !rulePackIDRe.MatchString(mf.ID) {
		return errors.New("规则包 ID 无效")
	}
	if mf.Name == "" {
		mf.Name = mf.ID
	}
	if strings.TrimSpace(mf.Version) == "" {
		return errors.New("规则包缺少 version")
	}
	var reg rule.Registry
	reg.Version = 1
	ruleFiles := 0
	for name, b := range files {
		if name == "manifest.json" {
			continue
		}
		partial, err := rule.Load(b)
		if err != nil {
			return fmt.Errorf("解析 %s 失败: %w", name, err)
		}
		for i := range partial.Rules {
			if len(partial.Rules[i].Command) > 0 {
				return fmt.Errorf("远程规则禁止使用 command: %s", partial.Rules[i].ID)
			}
		}
		reg.Rules = append(reg.Rules, partial.Rules...)
		ruleFiles++
	}
	if len(reg.Rules) == 0 {
		return errors.New("规则包内没有规则")
	}
	if errs := reg.Validate(); len(errs) > 0 {
		return fmt.Errorf("规则包校验失败: %s", errs[0].Error())
	}
	led := readRulePackLedger()
	prev, hadPrev := findInstalledRulePack(led, mf.ID)
	target := rulePackDir(mf.ID)
	stage := target + ".stage"
	_ = os.RemoveAll(stage)
	if err := os.MkdirAll(stage, 0o755); err != nil {
		return err
	}
	for name, b := range files {
		if name == "manifest.json" {
			continue
		}
		out := filepath.Join(stage, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			_ = os.RemoveAll(stage)
			return err
		}
		if err := os.WriteFile(out, b, 0o644); err != nil {
			_ = os.RemoveAll(stage)
			return err
		}
	}
	mb2, _ := json.MarshalIndent(mf, "", "  ")
	if err := os.WriteFile(filepath.Join(stage, "manifest.json"), mb2, 0o644); err != nil {
		_ = os.RemoveAll(stage)
		return err
	}
	if hadPrev {
		if err := os.RemoveAll(target); err != nil {
			_ = os.RemoveAll(stage)
			return err
		}
	}
	if err := os.Rename(stage, target); err != nil {
		_ = os.RemoveAll(stage)
		return err
	}
	entry := InstalledRulePack{
		ID: mf.ID, Name: mf.Name, Version: mf.Version, Description: mf.Description,
		Author: mf.Author, SHA256: sum, Source: source,
		InstalledAt: time.Now().UTC().Format(time.RFC3339), Enabled: true,
	}
	if hadPrev {
		entry.Enabled = prev.Enabled
	}
	removeInstalledRulePack(&led, mf.ID)
	led.Packs = append(led.Packs, entry)
	return writeRulePackLedger(led)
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
			return ""
		}
	}
	return "规则包未安装"
}

// ListInstalledRulePacks 返回本机已安装的规则包。
func (s *RuleStoreService) ListInstalledRulePacks() []InstalledPackDTO {
	led := readRulePackLedger()
	out := make([]InstalledPackDTO, 0, len(led.Packs))
	for _, p := range led.Packs {
		out = append(out, InstalledPackDTO{
			ID: p.ID, Name: p.Name, Version: p.Version, Description: p.Description,
			Author: p.Author, Source: p.Source, InstalledAt: p.InstalledAt,
			Enabled: p.Enabled, RuleCount: countPackRules(p.ID),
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

// enabledPackRegistry 载入所有已启用规则包，返回合并后的 Registry。
// 载入时再次校验并禁止 command，防止安装后的文件被手工篡改。
func enabledPackRegistry() (*rule.Registry, []string) {
	reg := &rule.Registry{Version: 1}
	led := readRulePackLedger()
	var warnings []string
	for _, p := range led.Packs {
		if !p.Enabled {
			continue
		}
		dir := rulePackDir(p.ID)
		var paths []string
		_ = filepath.WalkDir(dir, func(path string, e os.DirEntry, err error) error {
			if err != nil || e.IsDir() || !strings.HasSuffix(e.Name(), ".toml") {
				return nil
			}
			paths = append(paths, path)
			return nil
		})
		if len(paths) == 0 {
			warnings = append(warnings, "规则包 "+p.ID+" 无法读取")
			continue
		}
		var partial rule.Registry
		bad := false
		for _, path := range paths {
			b, err := os.ReadFile(path)
			if err != nil {
				bad = true
				break
			}
			one, err := rule.Load(b)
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
	return reg, warnings
}

// isPackRuleID 报告规则 ID 是否来自已启用的规则包，用于列表来源标记。
func isPackRuleID(id string) bool {
	reg, _ := enabledPackRegistry()
	return reg != nil && reg.FindRule(id) != nil
}
