//go:build ignore

// genAppCatalog 从上游公开数据生成 CachePal 内置的软件信息库。
//
// 用法（在仓库根目录）：
//
//	go run scripts/appcatalog/gen.go \
//	    -cask-json=/path/cask.json \
//	    -winget-root=/path/winget-pkgs/manifests \
//	    -out=internal/core/appcatalog/data/catalog.json.gz
//
// 数据获取：
//
//	curl -sSLO https://formulae.brew.sh/api/cask.json        # Homebrew Cask 全量
//	curl -sSL https://github.com/microsoft/winget-pkgs/archive/refs/heads/master.tar.gz | tar xz
//
// 产物是一份 gzip 压缩的 JSON，直接作为数据文件提交进本仓库
// （internal/core/appcatalog/data/catalog.json.gz），运行时经 go:embed 打包进二进制。
// 仓库内保留的是数据本体而不是 Go 字节切片源码：便于审阅 diff、便于通过
// GitHub 直接下载与校验，也避免几 MB 的源码文件拖慢编辑器。
//
// 翻译：描述字段默认译为中文（-translate=off 可关闭）。中文结果按英文原文
// 缓存在 data/zh-cache.json 中，重复运行只需翻译新增条目，也便于人工校对。
//
// 许可证：homebrew-cask 为 BSD-2-Clause，winget-pkgs 为 MIT，
// 署名信息见 appcatalog.Sources。
package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/HanoCode/CachePal/internal/core/appcatalog"
)

func main() {
	caskJSON := flag.String("cask-json", "", "formulae.brew.sh/api/cask.json 路径")
	wingetRoot := flag.String("winget-root", "", "winget-pkgs manifests 目录（可省略）")
	out := flag.String("out", "internal/core/appcatalog/data/catalog.json.gz", "输出数据文件")
	translate := flag.String("translate", "on", "是否把简介译为中文：on / off")
	cachePath := flag.String("zh-cache", "internal/core/appcatalog/data/zh-cache.json", "中文翻译缓存")
	baiduAppID := flag.String("baidu-appid", "", "百度翻译 APP ID（也可用环境变量 BAIDU_APPID）")
	baiduKey := flag.String("baidu-key", "", "百度翻译密钥（也可用环境变量 BAIDU_KEY）")
	deeplKey := flag.String("deepl-key", "", "DeepL API Key（也可用环境变量 DEEPL_API_KEY）")
	deeplURL := flag.String("deepl-url", "", "DeepL 端点，留空则按 key 后缀自动选择（:fx 为 Free 版）")
	liteURL := flag.String("lt-url", "", "LibreTranslate 端点（POST /translate），留空则不启用")
	liteKey := flag.String("lt-key", "", "LibreTranslate API Key（也可用环境变量 LIBRETRANSLATE_API_KEY）")
	useGoogle := flag.Bool("google", true, "是否把 Google 免密接口作为最后兜底")
	batchSize := flag.Int("batch", 50, "批量端点的每批条数（DeepL 上限 50，百度可到 100）")
	batchInterval := flag.Duration("batch-interval", 0, "两批之间的间隔（百度建议 2s）")
	flag.Parse()

	baiduID := *baiduAppID
	if baiduID == "" {
		baiduID = os.Getenv("BAIDU_APPID")
	}
	baiduSecret := *baiduKey
	if baiduSecret == "" {
		baiduSecret = os.Getenv("BAIDU_KEY")
	}

	deepl := *deeplKey
	if deepl == "" {
		deepl = os.Getenv("DEEPL_API_KEY")
	}
	lite := *liteKey
	if lite == "" {
		lite = os.Getenv("LIBRETRANSLATE_API_KEY")
	}
	// DeepL Free 版 key 以 :fx 结尾，必须走 api-free 域名；Pro 版走 api.deepl.com。
	dlURL := *deeplURL
	if dlURL == "" && deepl != "" {
		dlURL = "https://api.deepl.com/v2/translate"
		if strings.HasSuffix(deepl, ":fx") {
			dlURL = "https://api-free.deepl.com/v2/translate"
		}
	}
	if *liteURL == "" && lite != "" {
		liteURL = &defaultLibreURLValue
	}

	if *caskJSON == "" && *wingetRoot == "" {
		fmt.Fprintln(os.Stderr, "至少需要 -cask-json 或 -winget-root")
		os.Exit(2)
	}

	cat := appcatalog.Catalog{Version: appcatalog.SchemaVersion, BuiltAt: time.Now().UTC().Format(time.RFC3339)}
	if *caskJSON != "" {
		casks, err := loadCasks(*caskJSON)
		if err != nil {
			fmt.Fprintf(os.Stderr, "读取 cask 失败: %v\n", err)
			os.Exit(1)
		}
		cat.Casks = casks
	}
	if *wingetRoot != "" {
		pkgs, err := loadWinget(*wingetRoot)
		if err != nil {
			fmt.Fprintf(os.Stderr, "读取 winget 失败: %v\n", err)
			os.Exit(1)
		}
		cat.Winget = pkgs
	}

	// 用运行时同一份清洗逻辑，保证内置库与加载期结果一致。
	cleaned := appcatalog.CleanForBuild(cat)

	if *translate == "on" {
		applyTranslation(&cleaned, *cachePath, translateOpts{
			Baidu:         baiduConfig{AppID: baiduID, Key: baiduSecret, From: "en", To: "zh"},
			DeepL:         deeplConfig{URL: dlURL, APIKey: deepl, Target: "ZH"},
			Libre:         liteConfig{URL: *liteURL, APIKey: lite, Target: "zh-Hans"},
			UseGoogle:     *useGoogle,
			BatchSize:     *batchSize,
			BatchInterval: *batchInterval,
		})
	}

	if err := writeCatalog(cleaned, *out); err != nil {
		fmt.Fprintf(os.Stderr, "写入失败: %v\n", err)
		os.Exit(1)
	}
	if err := writeManifest(*out); err != nil {
		fmt.Fprintf(os.Stderr, "写入校验清单失败: %v\n", err)
		os.Exit(1)
	}
}

// ── 校验清单 ────────────────────────────────────────────────────────────────

// 为什么需要校验清单：GitHub 的 raw 下载不提供文件内容的 SHA-256（API 返回的
// `sha` 是 Git blob 的对象哈希，与内容哈希不同，无法用于校验）。而 AGENTS.md
// 硬约束 9 要求「必须通过 SHA-256 校验，缺少校验值时拒绝安装」，因此把内容
// 哈希单独作为一个文件与数据包一起提交在仓库里：
//
//	data/catalog.json.gz.sha256   ← 本工具生成
//	data/catalog.json.gz          ← 数据包本体
//
// 客户端先读清单拿到期望哈希，再下载数据包比对。两者在同一个提交里更新，
// 不会出现「清单已更新、数据未更新」的错配。格式与 sha256sum 输出兼容。

// writeManifest 计算数据包哈希并写出同目录的清单文件。
func writeManifest(catalogPath string) error {
	raw, err := os.ReadFile(catalogPath)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(raw)
	manifestPath := catalogPath + ".sha256"
	line := hex.EncodeToString(sum[:]) + "  " + filepath.Base(catalogPath) + "\n"
	if err := os.WriteFile(manifestPath, []byte(line), 0o644); err != nil {
		return err
	}
	fmt.Printf("写入 %s（sha256=%s…，%d 字节）\n", manifestPath, line[:16], len(raw))
	return nil
}

// defaultLibreURLValue 是 LibreTranslate 官方翻译接口。
var defaultLibreURLValue = "https://libretranslate.com/translate"

// ── 上游数据读取 ────────────────────────────────────────────────────────────

// caskFile 是 cask.json 中本生成器读取的字段。
type caskFile struct {
	Token      string         `json:"token"`
	Name       []string       `json:"name"`
	Desc       string         `json:"desc"`
	Deprecated bool           `json:"deprecated"`
	Disabled   bool           `json:"disabled"`
	Artifacts  []caskArtifact `json:"artifacts"`
}

type caskArtifact map[string]json.RawMessage

func loadCasks(path string) ([]appcatalog.Cask, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var raw []caskFile
	if err := json.NewDecoder(bufio.NewReaderSize(f, 1<<20)).Decode(&raw); err != nil {
		return nil, err
	}
	out := make([]appcatalog.Cask, 0, len(raw))
	for _, c := range raw {
		// 废弃/停用的 cask 不应再向用户展示简介或残留路径。
		if c.Deprecated || c.Disabled {
			continue
		}
		rec := appcatalog.Cask{Token: strings.TrimSpace(c.Token), Desc: strings.TrimSpace(c.Desc)}
		if len(c.Name) > 0 {
			rec.Name = strings.TrimSpace(c.Name[0])
		}
		if rec.Name == "" {
			rec.Name = rec.Token
		}
		for _, a := range c.Artifacts {
			if v, ok := a["app"]; ok {
				rec.Apps = append(rec.Apps, parseStringOrList(v)...)
			}
			if v, ok := a["zap"]; ok {
				rec.Zap = append(rec.Zap, parseZap(v)...)
			}
		}
		out = append(out, rec)
	}
	return out, nil
}

// parseStringOrList 兼容 "X.app" 与 ["X.app"]。
func parseStringOrList(raw json.RawMessage) []string {
	var one string
	if json.Unmarshal(raw, &one) == nil {
		return []string{one}
	}
	var many []string
	if json.Unmarshal(raw, &many) == nil {
		return many
	}
	return nil
}

// parseZap 从 zap 块里取出全部 trash 目标。
// zap 结构形如 [{"trash": "~/a"}, {"trash": ["~/b","~/c"]}]，
// 也可能夹带 rmdir / signal 等键，这里只取 trash。
func parseZap(raw json.RawMessage) []string {
	var items []map[string]json.RawMessage
	if json.Unmarshal(raw, &items) != nil {
		return nil
	}
	var out []string
	for _, item := range items {
		if v, ok := item["trash"]; ok {
			out = append(out, parseStringOrList(v)...)
		}
	}
	return out
}

// versionGreater 按数字段比较版本（"1.10.0" > "1.9.0"）。
func versionGreater(a, b string) bool {
	as := strings.FieldsFunc(a, func(r rune) bool { return r == '.' || r == '-' || r == '+' || r == '_' })
	bs := strings.FieldsFunc(b, func(r rune) bool { return r == '.' || r == '-' || r == '+' || r == '_' })
	for i := 0; i < len(as) || i < len(bs); i++ {
		var x, y string
		if i < len(as) {
			x = as[i]
		}
		if i < len(bs) {
			y = bs[i]
		}
		xn, xerr := strconv.Atoi(x)
		yn, yerr := strconv.Atoi(y)
		if xerr == nil && yerr == nil {
			if xn != yn {
				return xn > yn
			}
			continue
		}
		if x != y {
			return x > y
		}
	}
	return false
}

// loadWinget 扫描 winget-pkgs 的 manifests 目录，每个 PackageIdentifier
// 只保留最高版本的 locale.en-US.yaml。
func loadWinget(root string) ([]appcatalog.Winget, error) {
	type best struct {
		version string
		rec     appcatalog.Winget
	}
	found := map[string]best{}
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".locale.en-US.yaml") {
			return nil
		}
		rec, version, err := readWingetLocale(p)
		if err != nil || rec.ID == "" {
			return nil
		}
		if cur, ok := found[rec.ID]; !ok || versionGreater(version, cur.version) {
			found[rec.ID] = best{version: version, rec: rec}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	out := make([]appcatalog.Winget, 0, len(found))
	for _, b := range found {
		out = append(out, b.rec)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// readWingetLocale 从 defaultLocale 清单里提取字段。
// winget 的 YAML 是固定 schema 的扁平键值，顶层键名唯一；
// 这里只取需要的顶层标量，不引入 YAML 依赖（AGENTS.md 依赖不得用 latest）。
func readWingetLocale(path string) (appcatalog.Winget, string, error) {
	f, err := os.Open(path)
	if err != nil {
		return appcatalog.Winget{}, "", err
	}
	defer f.Close()
	var rec appcatalog.Winget
	var version string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if line == "" || line[0] == ' ' || line[0] == '-' || line[0] == '#' {
			continue
		}
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		val = strings.TrimSpace(val)
		switch key {
		case "PackageIdentifier":
			rec.ID = unquoteYAML(val)
		case "PackageVersion":
			version = unquoteYAML(val)
		case "PackageName":
			rec.Name = unquoteYAML(val)
		case "Publisher":
			rec.Publisher = unquoteYAML(val)
		case "ShortDescription":
			if val != ">" && val != "|" && val != ">-" && val != "|-" {
				rec.ShortDesc = unquoteYAML(val)
			}
		case "PackageUrl":
			rec.Homepage = unquoteYAML(val)
		case "ManifestType":
			if unquoteYAML(val) != "defaultLocale" {
				return appcatalog.Winget{}, "", fmt.Errorf("非 defaultLocale: %s", path)
			}
		}
	}
	return rec, version, sc.Err()
}

// unquoteYAML 去掉 YAML 标量两端的引号。
func unquoteYAML(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 {
		if (s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'') {
			return s[1 : len(s)-1]
		}
	}
	return s
}

// ── 输出 ────────────────────────────────────────────────────────────────────

// cleanDesc 清理上游描述里的引号噪声。
// 实测 cask 里有 `"Brain-like" Knowledge Management`、`”All-platform” P2P`
// 这类包裹写法，直接送去翻译会保留多余的引号。
func cleanDesc(s string) string {
	s = strings.TrimSpace(s)
	// 去掉整条被单/双引号包裹的情况（仅当首尾同种引号且内部无同名引号时）。
	for _, q := range []string{`"`, `'`} {
		if len(s) > 2 && strings.HasPrefix(s, q) && strings.HasSuffix(s, q) &&
			!strings.Contains(s[1:len(s)-1], q) {
			s = strings.TrimSpace(s[1 : len(s)-1])
			break
		}
	}
	// 折叠连续空白与首尾的成对引号残留。
	s = strings.Join(strings.Fields(s), " ")
	s = strings.Trim(s, "'\"")
	return strings.TrimSpace(s)
}

// applyTranslation 把 Catalog 里的英文简介替换为中文（结果按原文缓存在 zhCache）。
// 已缓存的条目直接复用，只有新条目才会请求网络。
func applyTranslation(c *appcatalog.Catalog, cachePath string, opts translateOpts) {
	// 先统一清理描述，保证缓存键与最终写入的数据一致。
	for i := range c.Casks {
		c.Casks[i].Desc = cleanDesc(c.Casks[i].Desc)
	}
	for i := range c.Winget {
		c.Winget[i].ShortDesc = cleanDesc(c.Winget[i].ShortDesc)
	}

	texts := make([]string, 0, len(c.Casks)+len(c.Winget))
	for i := range c.Casks {
		texts = append(texts, c.Casks[i].Desc)
	}
	for i := range c.Winget {
		texts = append(texts, c.Winget[i].ShortDesc)
	}

	cache, _ := translateAll(texts, cachePath, opts)

	// 用中文替换；缓存里没有的条目（翻译失败的）保留英文原文，由运行时决定是否展示。
	for i := range c.Casks {
		if zh := cache[c.Casks[i].Desc]; zh != "" {
			c.Casks[i].Desc = zh
		}
	}
	for i := range c.Winget {
		if zh := cache[c.Winget[i].ShortDesc]; zh != "" {
			c.Winget[i].ShortDesc = zh
		}
	}
}

// writeCatalog 序列化、压缩并写入数据文件（不是 Go 源码）。
func writeCatalog(cat appcatalog.Catalog, out string) error {
	body, err := json.Marshal(cat)
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return err
	}
	if _, err := zw.Write(body); err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}
	// 先写临时文件再改名，避免中断留下半份数据。
	tmp := out + ".tmp"
	if err := os.WriteFile(tmp, buf.Bytes(), 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, out); err != nil {
		_ = os.Remove(tmp)
		return err
	}

	zapCount := 0
	for _, c := range cat.Casks {
		zapCount += len(c.Zap)
	}
	fmt.Printf("写入 %s：cask %d 条（zap %d 条），winget %d 条，%d → %d 字节（%.0f%%）\n",
		out, len(cat.Casks), zapCount, len(cat.Winget), len(body), buf.Len(),
		100*float64(buf.Len())/float64(len(body)))
	return nil
}
