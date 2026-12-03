//go:build ignore

// rulepack 是规则商店的发布工具：把源码目录里的每个规则包构建成 zip、
// 复用客户端同一套规则校验、生成 registry.json，并可对清单签名。
//
// 用法（在仓库根目录）：
//
//	# 构建 + 校验 + 生成清单（产物写到 rules/）
//	go run scripts/rulepack/rulepack.go build -src rules-packs -out rules \
//	    -pack-url https://github.com/HanoCode/CachePal/releases/download/rulepacks
//
//	# 只校验产出目录（清单 + 每个包）
//	go run scripts/rulepack/rulepack.go verify -out rules
//
//	# 生成签名密钥（私钥写到仓库外，公钥打印出来用于 -pin）
//	go run scripts/rulepack/rulepack.go keygen -key ~/.cachepal/rulepack.key
//
//	# 用私钥给 rules/registry.json 签名（原地重写）
//	go run scripts/rulepack/rulepack.go sign -out rules -key ~/.cachepal/rulepack.key
//
// 包源码目录结构（rules-packs/<id>/pack.json + 任意 *.toml）：
//
//	rules-packs/frontend-caches/pack.json
//	rules-packs/frontend-caches/rules/pnpm.toml
//
// 产物规则包结构（客户端要求，见 docs/rule-store-api.md）：
//
//	manifest.json
//	rules/*.toml
//
// 校验一律复用 internal/core/rule 的 Load / Registry.Validate，与客户端保持
// 同一条判定链；此外这里额外强制：包内规则 id 必须以 "<包ID>/" 开头（合并进
// 同一个注册表时避免与内置或其他包重名而被静默覆盖）、禁止 command、平台取值合法。
package main

import (
	"archive/zip"
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/HanoCode/CachePal/internal/core/rule"
)

// packSource 是 rules-packs/<id>/pack.json 的内容：面向人的元数据。
type packSource struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Version       string   `json:"version"`
	Description   string   `json:"description"`
	Author        string   `json:"author,omitempty"`
	Homepage      string   `json:"homepage,omitempty"`
	Category      string   `json:"category,omitempty"`
	Tags          []string `json:"tags,omitempty"`
	Platforms     []string `json:"platforms,omitempty"`
	MinAppVersion string   `json:"minAppVersion,omitempty"`
	Verified      bool     `json:"verified,omitempty"`
	Warnings      []string `json:"warnings,omitempty"`
}

// registryEntry 与客户端 services.RuleCatalogEntry 一一对应。
// 这里独立声明而不是导入 services（那会把 Wails 依赖拖进工具）。
type registryEntry struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Version       string   `json:"version"`
	Description   string   `json:"description"`
	Author        string   `json:"author,omitempty"`
	URL           string   `json:"url"`
	SHA256        string   `json:"sha256"`
	RuleCount     int      `json:"ruleCount,omitempty"`
	Homepage      string   `json:"homepage,omitempty"`
	MinAppVersion string   `json:"minAppVersion,omitempty"`
	Platforms     []string `json:"platforms,omitempty"`
	Category      string   `json:"category,omitempty"`
	Tags          []string `json:"tags,omitempty"`
	Verified      bool     `json:"verified,omitempty"`
	Warnings      []string `json:"warnings,omitempty"`
}

// registryFile 与客户端 services.RuleCatalog 结构一致（字段名与顺序保持一致，
// 签名断言由客户端按同一结构重新编码，这里也必须用同一结构编码）。
type registryFile struct {
	Version     int                `json:"version"`
	Packs       []registryEntry    `json:"packs"`
	GeneratedAt string             `json:"generatedAt,omitempty"`
	Revoked     []string           `json:"revoked,omitempty"`
	Signature   *registrySignature `json:"signature,omitempty"`
}

type registrySignature struct {
	Alg string `json:"alg"`
	Key string `json:"key"`
	Sig string `json:"sig"`
}

// manifestFile 与客户端 services.RulePackManifest 一致。
type manifestFile struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Version      string `json:"version"`
	Description  string `json:"description,omitempty"`
	Author       string `json:"author,omitempty"`
	RuleCount    int    `json:"ruleCount,omitempty"`
	SourcePackID string `json:"sourcePackId,omitempty"`
	SourceSHA256 string `json:"sourceSHA256,omitempty"`
}

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "build":
		err = cmdBuild(os.Args[2:])
	case "verify":
		err = cmdVerify(os.Args[2:])
	case "keygen":
		err = cmdKeygen(os.Args[2:])
	case "sign":
		err = cmdSign(os.Args[2:])
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "错误："+err.Error())
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "用法：go run scripts/rulepack/rulepack.go <build|verify|keygen|sign> [参数]")
}

func cmdBuild(args []string) error {
	fs := flag.NewFlagSet("build", flag.ExitOnError)
	src := fs.String("src", "rules-packs", "规则包源码目录")
	out := fs.String("out", "rules", "产出目录（registry.json + packs/）")
	packURL := fs.String("pack-url", "", "规则包下载地址前缀；空则用相对路径 packs/")
	revokedPath := fs.String("revoked", "", "撤回列表 JSON（字符串数组）")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(*out, "packs"), 0o755); err != nil {
		return err
	}
	entries, err := os.ReadDir(*src)
	if err != nil {
		return fmt.Errorf("读取源码目录：%w", err)
	}
	var packs []registryEntry
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		entry, err := buildOne(filepath.Join(*src, e.Name()), *out, *packURL)
		if err != nil {
			return fmt.Errorf("构建 %s：%w", e.Name(), err)
		}
		packs = append(packs, entry)
	}
	sort.Slice(packs, func(i, j int) bool { return packs[i].ID < packs[j].ID })

	reg := registryFile{
		Version:     1,
		Packs:       packs,
		GeneratedAt: time.Now().UTC().Format(time.RFC3339),
	}
	if *revokedPath != "" {
		b, err := os.ReadFile(*revokedPath)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(b, &reg.Revoked); err != nil {
			return fmt.Errorf("解析撤回列表：%w", err)
		}
	}
	if err := writeJSON(filepath.Join(*out, "registry.json"), reg); err != nil {
		return err
	}
	fmt.Printf("已生成 %s：%d 个规则包\n", filepath.Join(*out, "registry.json"), len(packs))
	for _, p := range packs {
		fmt.Printf("  - %-28s v%-8s %3d 条规则  %s\n", p.ID, p.Version, p.RuleCount, p.SHA256[:12])
	}
	return nil
}

// buildOne 构建单个包：读取 pack.json、拼装 zip、校验、写盘并返回清单条目。
func buildOne(dir, out, packURL string) (registryEntry, error) {
	var meta packSource
	mb, err := os.ReadFile(filepath.Join(dir, "pack.json"))
	if err != nil {
		return registryEntry{}, fmt.Errorf("缺少 pack.json：%w", err)
	}
	if err := json.Unmarshal(mb, &meta); err != nil {
		return registryEntry{}, fmt.Errorf("解析 pack.json：%w", err)
	}
	if meta.ID == "" {
		meta.ID = filepath.Base(dir)
	}
	if err := validatePackMeta(meta); err != nil {
		return registryEntry{}, err
	}
	tomls, err := collectTOML(dir)
	if err != nil {
		return registryEntry{}, err
	}
	if len(tomls) == 0 {
		return registryEntry{}, fmt.Errorf("目录里没有 .toml 规则文件")
	}
	reg, err := loadAndValidateRules(tomls, meta.ID)
	if err != nil {
		return registryEntry{}, err
	}

	manifest := manifestFile{
		ID: meta.ID, Name: meta.Name, Version: meta.Version,
		Description: meta.Description, Author: meta.Author, RuleCount: len(reg.Rules),
	}
	mj, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return registryEntry{}, err
	}

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	// zip 内的文件名与修改时间固定，保证同样输入得到同样字节（sha256 可复现）。
	if err := addZipFile(zw, "manifest.json", mj); err != nil {
		return registryEntry{}, err
	}
	names := make([]string, 0, len(tomls))
	for name := range tomls {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if err := addZipFile(zw, "rules/"+name, tomls[name]); err != nil {
			return registryEntry{}, err
		}
	}
	if err := zw.Close(); err != nil {
		return registryEntry{}, err
	}
	sum := sha256.Sum256(buf.Bytes())
	file := fmt.Sprintf("%s-%s.zip", meta.ID, meta.Version)
	if err := os.WriteFile(filepath.Join(out, "packs", file), buf.Bytes(), 0o644); err != nil {
		return registryEntry{}, err
	}
	url := "packs/" + file
	if packURL != "" {
		url = strings.TrimSuffix(packURL, "/") + "/" + file
	}
	return registryEntry{
		ID: meta.ID, Name: meta.Name, Version: meta.Version, Description: meta.Description,
		Author: meta.Author, URL: url, SHA256: hex.EncodeToString(sum[:]),
		RuleCount: len(reg.Rules), Homepage: meta.Homepage, MinAppVersion: meta.MinAppVersion,
		Platforms: meta.Platforms, Category: meta.Category, Tags: meta.Tags,
		Verified: meta.Verified, Warnings: meta.Warnings,
	}, nil
}

func validatePackMeta(m packSource) error {
	if !rulePackIDValid(m.ID) {
		return fmt.Errorf("包 ID 只能是小写字母、数字、点、下划线、连字符：%q", m.ID)
	}
	if strings.TrimSpace(m.Name) == "" {
		return fmt.Errorf("%s：缺少 name", m.ID)
	}
	if strings.TrimSpace(m.Version) == "" {
		return fmt.Errorf("%s：缺少 version", m.ID)
	}
	for _, p := range m.Platforms {
		switch strings.ToLower(p) {
		case "darwin", "linux", "windows":
		default:
			return fmt.Errorf("%s：platforms 含非法值 %q", m.ID, p)
		}
	}
	return nil
}

func rulePackIDValid(id string) bool {
	if len(id) < 2 || len(id) > 64 {
		return false
	}
	for i, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			if i == 0 && !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9') {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// collectTOML 读取目录下所有 .toml（递归），键为相对路径。
func collectTOML(dir string) (map[string][]byte, error) {
	out := map[string][]byte{}
	err := filepath.WalkDir(dir, func(path string, e os.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		if !strings.HasSuffix(strings.ToLower(e.Name()), ".toml") {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		// 产物只接受单层 rules/*.toml：把子目录压平并加前缀，避免同名覆盖。
		name := strings.ReplaceAll(rel, string(filepath.Separator), "__")
		if _, dup := out[name]; dup {
			return fmt.Errorf("文件名冲突：%s", name)
		}
		out[name] = b
		return nil
	})
	return out, err
}

// loadAndValidateRules 用客户端同一套加载器解析并校验，外加发布侧约束。
func loadAndValidateRules(tomls map[string][]byte, packID string) (*rule.Registry, error) {
	reg := &rule.Registry{Version: 1}
	prefix := packID + "/"
	seen := map[string]string{}
	for name, b := range tomls {
		one, err := rule.Load(b)
		if err != nil {
			return nil, fmt.Errorf("%s：%w", name, err)
		}
		for i := range one.Rules {
			r := &one.Rules[i]
			if len(r.Command) > 0 {
				return nil, fmt.Errorf("%s：规则 %s 使用了 command，远程包禁止", name, r.ID)
			}
			if !strings.HasPrefix(r.ID, prefix) {
				return nil, fmt.Errorf("%s：规则 id %q 必须以 %q 开头（避免与内置规则或其他包重名）", name, r.ID, prefix)
			}
			if prev, ok := seen[r.ID]; ok {
				return nil, fmt.Errorf("规则 id %q 重复：%s 与 %s", r.ID, prev, name)
			}
			seen[r.ID] = name
		}
		reg.Rules = append(reg.Rules, one.Rules...)
		reg.Protected = append(reg.Protected, one.Protected...)
		reg.ProtectedPaths = append(reg.ProtectedPaths, one.ProtectedPaths...)
	}
	if len(reg.Rules) == 0 {
		return nil, fmt.Errorf("没有规则")
	}
	if errs := reg.Validate(); len(errs) > 0 {
		return nil, fmt.Errorf("规则校验失败：%s", errs[0].Error())
	}
	return reg, nil
}

// addZipFile 以固定元数据写入一个文件，保证构建可复现。
func addZipFile(zw *zip.Writer, name string, body []byte) error {
	h := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC)}
	h.SetMode(0o644)
	w, err := zw.CreateHeader(h)
	if err != nil {
		return err
	}
	_, err = w.Write(body)
	return err
}

func cmdVerify(args []string) error {
	fs := flag.NewFlagSet("verify", flag.ExitOnError)
	out := fs.String("out", "rules", "产出目录")
	if err := fs.Parse(args); err != nil {
		return err
	}
	b, err := os.ReadFile(filepath.Join(*out, "registry.json"))
	if err != nil {
		return err
	}
	var reg registryFile
	if err := json.Unmarshal(b, &reg); err != nil {
		return fmt.Errorf("解析 registry.json：%w", err)
	}
	if reg.Version < 1 {
		return fmt.Errorf("registry version 无效")
	}
	ids := map[string]bool{}
	problems := 0
	for _, p := range reg.Packs {
		if ids[p.ID] {
			fmt.Printf("✗ %s：ID 重复\n", p.ID)
			problems++
		}
		ids[p.ID] = true
		if len(p.SHA256) != 64 {
			fmt.Printf("✗ %s：sha256 缺失或长度不对\n", p.ID)
			problems++
			continue
		}
		if p.URL == "" {
			fmt.Printf("✗ %s：缺少 url\n", p.ID)
			problems++
			continue
		}
		// 指向本机回环的地址按产出目录里的文件校验；远端地址需要先下载，跳过。
		packPath, local := localPackPath(p.URL, *out)
		if !local {
			fmt.Printf("· %s：远端地址 %s 未下载，跳过包体校验（清单与 sha256 已检查）\n", p.ID, p.URL)
			continue
		}
		body, err := os.ReadFile(packPath)
		if err != nil {
			fmt.Printf("✗ %s：读不到包 %s（发布前需同时上传规则包）\n", p.ID, packPath)
			problems++
			continue
		}
		sum := sha256.Sum256(body)
		if hex.EncodeToString(sum[:]) != strings.ToLower(p.SHA256) {
			fmt.Printf("✗ %s：sha256 与清单不一致\n", p.ID)
			problems++
			continue
		}
		if err := verifyPackFile(packPath, p.ID); err != nil {
			fmt.Printf("✗ %s：%v\n", p.ID, err)
			problems++
			continue
		}
		fmt.Printf("✓ %s v%s\n", p.ID, p.Version)
	}
	for _, id := range reg.Revoked {
		if !ids[id] {
			fmt.Printf("· 撤回列表含未发布的 ID：%s（可忽略）\n", id)
		}
	}
	if problems > 0 {
		return fmt.Errorf("%d 处问题", problems)
	}
	fmt.Printf("校验通过：%d 个规则包\n", len(reg.Packs))
	return nil
}

// localPackPath 把清单里的包地址映射到产出目录下的文件。
// 相对地址与回环地址视为本地文件；其他远端地址返回 false。
func localPackPath(raw, out string) (string, bool) {
	if !strings.Contains(raw, "://") {
		return filepath.Join(out, filepath.FromSlash(raw)), true
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", false
	}
	host := u.Hostname()
	if host != "localhost" && host != "127.0.0.1" && host != "::1" {
		return "", false
	}
	return filepath.Join(out, "packs", filepath.Base(u.Path)), true
}

// verifyPackFile 按客户端的规则打开 zip 并校验内容。
func verifyPackFile(path, wantID string) error {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return err
	}
	defer zr.Close()
	tomls := map[string][]byte{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			return err
		}
		b := new(bytes.Buffer)
		if _, err := b.ReadFrom(rc); err != nil {
			rc.Close()
			return err
		}
		rc.Close()
		switch {
		case f.Name == "manifest.json":
			var mf manifestFile
			if err := json.Unmarshal(b.Bytes(), &mf); err != nil {
				return fmt.Errorf("manifest.json 无效：%w", err)
			}
			if mf.ID != wantID {
				return fmt.Errorf("manifest.id=%q 与清单 id=%q 不一致", mf.ID, wantID)
			}
		case strings.HasPrefix(f.Name, "rules/") && strings.HasSuffix(f.Name, ".toml"):
			if strings.Contains(strings.TrimPrefix(f.Name, "rules/"), "/") {
				return fmt.Errorf("规则只允许单层 rules/*.toml：%s", f.Name)
			}
			tomls[strings.TrimPrefix(f.Name, "rules/")] = b.Bytes()
		default:
			return fmt.Errorf("包含不允许的文件：%s", f.Name)
		}
	}
	if len(tomls) == 0 {
		return fmt.Errorf("没有规则文件")
	}
	_, err = loadAndValidateRules(tomls, wantID)
	return err
}

func cmdKeygen(args []string) error {
	fs := flag.NewFlagSet("keygen", flag.ExitOnError)
	keyPath := fs.String("key", "", "私钥输出路径（必须放在仓库外）")
	pin := fs.Bool("pin", false, "把公钥打印成 services.defaultRuleStorePublicKey 的覆盖参数")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *keyPath == "" {
		return fmt.Errorf("必须指定 -key")
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	if err := os.WriteFile(*keyPath, []byte(base64.StdEncoding.EncodeToString(priv)), 0o600); err != nil {
		return err
	}
	pubB64 := base64.StdEncoding.EncodeToString(pub)
	fmt.Printf("私钥已写入 %s（权限 0600，切勿提交）\n", *keyPath)
	fmt.Printf("公钥：%s\n", pubB64)
	fmt.Printf("指纹：%s\n", keyFingerprint(pub))
	if *pin {
		fmt.Printf("\n钉住到客户端（构建参数）：\n-X github.com/HanoCode/CachePal/internal/services.defaultRuleStorePublicKey=%s\n", pubB64)
	}
	return nil
}

func cmdSign(args []string) error {
	fs := flag.NewFlagSet("sign", flag.ExitOnError)
	out := fs.String("out", "rules", "产出目录")
	keyPath := fs.String("key", "", "私钥文件")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *keyPath == "" {
		return fmt.Errorf("必须指定 -key")
	}
	kb, err := os.ReadFile(*keyPath)
	if err != nil {
		return err
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(kb)))
	if err != nil || len(raw) != ed25519.PrivateKeySize {
		return fmt.Errorf("私钥文件无效")
	}
	priv := ed25519.PrivateKey(raw)
	path := filepath.Join(*out, "registry.json")
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var reg registryFile
	if err := json.Unmarshal(b, &reg); err != nil {
		return err
	}
	reg.Signature = nil
	assertion, err := json.Marshal(reg)
	if err != nil {
		return err
	}
	reg.Signature = &registrySignature{
		Alg: "ed25519",
		Key: keyFingerprint(priv.Public().(ed25519.PublicKey)),
		Sig: base64.StdEncoding.EncodeToString(ed25519.Sign(priv, assertion)),
	}
	if err := writeJSON(path, reg); err != nil {
		return err
	}
	fmt.Printf("已签名 %s（指纹 %s）\n", path, reg.Signature.Key)
	return nil
}

func keyFingerprint(pub []byte) string {
	sum := sha256.Sum256(pub)
	return hex.EncodeToString(sum[:])[:16]
}

// writeJSON 以固定格式写 JSON：两空格缩进、结尾换行，便于 diff 审阅。
func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	return os.WriteFile(path, b, 0o644)
}
