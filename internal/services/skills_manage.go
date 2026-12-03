package services

// 技能管理进阶功能（对齐 cleanzo 的 skills-update / skill-catalog 设计）：
// 来源记录（origin）、GitHub 目录树对比（检查更新）、归档下载校验（升级）、
// 仓库浏览与 skills.sh 搜索（添加技能）。
//
// 与 cleanzo 的差异：CachePal 没有「每技能多副本 + 使用观察」模型，来源按
// 技能文件夹（清单里的实体目录）逐个记录；cc-switch / Windows 交换逻辑不复刻。
// 所有网络内容只落盘到技能目录内，安装/升级前先做树哈希校验（mismatch 拒装）。

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/HanoCode/CachePal/internal/core/executil"
)

// SkillUpdateDTO 是 Wails 对外暴露的来源更新状态。
// 单独定义 DTO，避免把内部扫描结构直接绑定到前端。
type SkillUpdateDTO struct {
	Path      string      `json:"path"`
	Name      string      `json:"name"`
	Origin    SkillOrigin `json:"origin"`
	Local     string      `json:"local"`
	Remote    string      `json:"remote"`
	Status    string      `json:"status"`
	Modified  bool        `json:"modified"`
	Error     string      `json:"error,omitempty"`
	CheckedAt int64       `json:"checkedAt"`
}

// execCommandContext 集中封装外部命令创建，便于测试替换和审计调用点。
// 已收敛到固定系统目录查找（executil.Lookup），不再读 PATH。
var execCommandContext = exec.CommandContext

// withinPath 判断 path 是否位于 root 下（root 本身也算在内）。
// 使用 filepath.Rel 而不是字符串前缀，避免 /foo/bar2 被误判为 /foo/bar 子路径。
func withinPath(path, root string) bool {
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(path))
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// ── 来源与更新状态 ────────────────────────────────────────────────────────────

const (
	originCachepal  = "cachepal"   // CachePal 目录安装/升级写入的来源
	originSkillsCLI = "skills-cli" // ~/.agents/.skill-lock.json 记录的来源
	originSkillGit  = "git"        // .git 工作区，用自身远端作来源
)

// SkillOrigin 是一个技能文件夹的来源。
type SkillOrigin struct {
	Kind   string `json:"kind"`   // cachepal, skills-cli, git
	Repo   string `json:"repo"`   // GitHub owner/name；非 GitHub 为空
	Ref    string `json:"ref"`    // 分支/标签；空 = 默认分支
	Path   string `json:"path"`   // 仓库内目录；空 = 仓库根
	Remote string `json:"remote"` // git 远端 URL（git 来源用）
	Tree   string `json:"tree"`   // 安装时的 git tree 哈希；未知为空
}

// SkillUpdate 是一个技能文件夹的更新状态。
type SkillUpdate struct {
	Path      string      `json:"path"`
	Name      string      `json:"name"`
	Origin    SkillOrigin `json:"origin"`
	Local     string      `json:"local"`    // 当前树哈希
	Remote    string      `json:"remote"`   // 上游树哈希；检查前为空
	Status    string      `json:"status"`   // unknown, current, update, missing, error
	Modified  bool        `json:"modified"` // 与安装时哈希不一致（本地改过）
	Error     string      `json:"error,omitempty"`
	CheckedAt int64       `json:"checkedAt"`
}

// SkillUpgradeRequest 请求升级一个文件夹。
type SkillUpgradeRequest struct {
	Path  string `json:"path"`
	Force bool   `json:"force"` // 覆盖本地改动
}

// SkillUpgradeResult 报告一次升级。
type SkillUpgradeResult struct {
	Path  string `json:"path"`
	Tree  string `json:"tree,omitempty"`
	Error string `json:"error,omitempty"`
}

var (
	skillUpdateHTTP   = &http.Client{Transport: skillTransport()}
	skillListTimeout  = 60 * time.Second
	skillGitTimeout   = 60 * time.Second
	skillGitHubAPI    = "https://api.github.com"
	skillCodeload     = "https://codeload.github.com"
	skillArchiveLimit = int64(256 << 20)
	skillUnpackLimit  = int64(2 << 30)
	skillEntryLimit   = 200000
)

func skillTransport() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.ResponseHeaderTimeout = 60 * time.Second
	return t
}

func skillGit(ctx context.Context, dir string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, skillGitTimeout)
	defer cancel()
	// 固定系统目录解析 git：不读 PATH，避免用户可写目录里的同名程序被选中。
	gitPath, lookErr := executil.Lookup("git")
	if lookErr != nil {
		return nil, lookErr
	}
	cmd := execCommandContext(ctx, gitPath, args...)
	cmd.Dir = dir
	// 技能仓库来自第三方：禁止终端提示、禁止 global/system 配置与用户 hooks，
	// 防止恶意 .git/hooks 或 core.fsmonitor 在读取时执行任意命令。
	cmd.Env = append(os.Environ(),
		"GIT_TERMINAL_PROMPT=0",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL="+os.DevNull,
	)
	if cmd.Args != nil {
		cmd.Args = append(cmd.Args[:1], append([]string{"-c", "core.hooksPath=" + os.DevNull, "-c", "core.fsmonitor="}, cmd.Args[1:]...)...)
	}
	out, err := cmd.Output()
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	return out, err
}

var (
	errSkillNoOrigin    = errors.New("no-origin")
	errSkillModified    = errors.New("modified")
	errSkillMismatch    = errors.New("mismatch")
	errSkillNotFound    = errors.New("not-found")
	errSkillRate        = errors.New("rate-limited")
	errSkillNotEntry    = errors.New("not-a-skill")
	errSkillChanged     = errors.New("changed-during-upgrade")
	errSkillTooLarge    = errors.New("too-large")
	errSkillTooMany     = errors.New("too-many-entries")
	errInvalidRepo      = errors.New("invalid-repository")
	errInvalidRef       = errors.New("invalid-ref")
	errInvalidSkillPath = errors.New("invalid-skill-path")
	errInvalidQuery     = errors.New("invalid-query")
	errInvalidTarget    = errors.New("invalid-install-target")
	errDestExists       = errors.New("destination-exists")
	errGitOwned         = errors.New("git-owned")
	errTooManySkills    = errors.New("too-many-skills")
	errTruncated        = errors.New("truncated")
)

// ── Git tree 哈希（与 git 的目录树哈希一致，用于来源比对）─────────────────────

// gitTreeHash 计算一个文件夹作为 git tree 的哈希：文件是 blob（可执行位
// 100755），软链是 120000，目录是子树；跳过 .git 与 git 装不下的空目录。
// recorded 是来源的文件清单（相对路径 → git mode），有清单时排除来源里
// 没有的 .DS_Store（Finder 自造文件）。
func gitTreeHash(dir string, recorded ...map[string]string) (string, error) {
	var modes map[string]string
	if len(recorded) > 0 {
		modes = recorded[0]
	}
	h, empty, err := gitTreeWithModes(dir, dir, modes)
	if err != nil {
		return "", err
	}
	if empty {
		return "4b825dc642cb6eb9a060e54bf8d69288fbee4904", nil
	}
	return h, nil
}

func gitTreeWithModes(dir, base string, modes map[string]string) (hash string, empty bool, err error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", false, err
	}
	type entry struct {
		mode, name, sortKey string
		hash                []byte
	}
	var list []entry
	for _, e := range entries {
		name := e.Name()
		if name == ".git" {
			continue
		}
		p := filepath.Join(dir, name)
		if name == ".DS_Store" && modes != nil {
			if rel, _ := filepath.Rel(base, p); modes[filepath.ToSlash(rel)] == "" {
				continue
			}
		}
		info, err := os.Lstat(p)
		if err != nil {
			return "", false, err
		}
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			target, err := os.Readlink(p)
			if err != nil {
				return "", false, err
			}
			list = append(list, entry{"120000", name, name, gitObject("blob", []byte(target))})
		case info.IsDir():
			sub, subEmpty, err := gitTreeWithModes(p, base, modes)
			if err != nil {
				return "", false, err
			}
			if subEmpty {
				continue
			}
			b, _ := hex.DecodeString(sub)
			list = append(list, entry{"40000", name, name + "/", b})
		case info.Mode().IsRegular():
			data, err := os.ReadFile(p)
			if err != nil {
				return "", false, err
			}
			mode := "100644"
			if info.Mode()&0o111 != 0 {
				mode = "100755"
			}
			list = append(list, entry{mode, name, name, gitObject("blob", data)})
		}
	}
	if len(list) == 0 {
		return "", true, nil
	}
	sort.Slice(list, func(i, j int) bool { return list[i].sortKey < list[j].sortKey })
	var body []byte
	for _, e := range list {
		body = append(body, e.mode+" "+e.name+"\x00"...)
		body = append(body, e.hash...)
	}
	return hex.EncodeToString(gitObject("tree", body)), false, nil
}

func gitObject(kind string, data []byte) []byte {
	h := sha1.New()
	fmt.Fprintf(h, "%s %d\x00", kind, len(data))
	h.Write(data)
	return h.Sum(nil)
}

// ── 来源记录（skill-records.json，与 settings.json 同目录）────────────────────

func skillsDataDir() string {
	if cfg, err := os.UserConfigDir(); err == nil && cfg != "" {
		return filepath.Join(cfg, "CachePal")
	}
	return filepath.Join(homeDir(), ".cachepal")
}

type skillRecord struct {
	Origin    SkillOrigin       `json:"origin"`
	UpdatedAt int64             `json:"updatedAt"`
	Modes     map[string]string `json:"modes,omitempty"`
}

var skillRecordMu sync.Mutex

func loadSkillRecords() map[string]skillRecord {
	out := map[string]skillRecord{}
	data, err := os.ReadFile(filepath.Join(skillsDataDir(), "skill-records.json"))
	if err == nil {
		_ = json.Unmarshal(data, &out)
	}
	return out
}

func saveSkillRecord(folder string, rec skillRecord) error {
	skillRecordMu.Lock()
	defer skillRecordMu.Unlock()
	all := loadSkillRecords()
	all[folder] = rec
	data, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return err
	}
	p := filepath.Join(skillsDataDir(), "skill-records.json")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// ── 来源识别 ─────────────────────────────────────────────────────────────────

var skillGithubURL = regexp.MustCompile(`^(?:https?://|git@|ssh://git@)github\.com[/:]([^/]+)/([^/]+?)(?:\.git)?/?$`)
var skillRepoNameRe = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)

func githubRepoOf(u string) string {
	if m := skillGithubURL.FindStringSubmatch(strings.TrimSpace(u)); m != nil {
		return m[1] + "/" + m[2]
	}
	return ""
}

// skillOriginOf 识别一个技能文件夹的来源：git 工作区 → 远端；否则用记录；
// 最后尝试 ~/.agents/.skill-lock.json（npx skills 的安装记录）。
func (s *SkillsService) skillOriginOf(ctx context.Context, folder, name string) SkillOrigin {
	if _, err := os.Lstat(filepath.Join(folder, ".git")); err == nil {
		if remote, err := skillGit(ctx, folder, "remote", "get-url", "origin"); err == nil {
			remoteURL := strings.TrimSpace(string(remote))
			o := SkillOrigin{Kind: originSkillGit, Remote: remoteURL, Repo: githubRepoOf(remoteURL)}
			if b, err := skillGit(ctx, folder, "rev-parse", "--abbrev-ref", "HEAD"); err == nil {
				if br := strings.TrimSpace(string(b)); br != "HEAD" && br != "" {
					o.Ref = br
				}
			}
			return o
		}
	}
	if r, ok := loadSkillRecords()[folder]; ok && r.Origin.Repo != "" {
		return r.Origin
	}
	// npx skills 写的 lock：按技能名匹配 ~/.agents/skills 下的直装目录。
	if data, err := os.ReadFile(filepath.Join(homeDir(), ".agents", ".skill-lock.json")); err == nil {
		var lock struct {
			Skills map[string]struct {
				Source     string `json:"source"`
				SourceType string `json:"sourceType"`
				SourceURL  string `json:"sourceUrl"`
				Ref        string `json:"ref"`
				SkillPath  string `json:"skillPath"`
				FolderHash string `json:"skillFolderHash"`
			} `json:"skills"`
		}
		if json.Unmarshal(data, &lock) == nil {
			agentsDir := filepath.Clean(expandSkillPath("~/.agents/skills", homeDir()))
			if filepath.Dir(folder) == agentsDir {
				if e, ok := lock.Skills[name]; ok {
					repo := githubRepoOf(e.SourceURL)
					if repo == "" && e.SourceType == "github" {
						repo = strings.TrimSuffix(strings.TrimSpace(e.Source), ".git")
					}
					if repo != "" && skillRepoNameRe.MatchString(repo) {
						p := path.Clean(strings.TrimPrefix(e.SkillPath, "/"))
						if path.Base(p) == "SKILL.md" {
							p = path.Dir(p)
						}
						if p == "." {
							p = ""
						}
						return SkillOrigin{Kind: originSkillsCLI, Repo: repo, Ref: e.Ref, Path: p, Tree: e.FolderHash}
					}
				}
			}
		}
	}
	return SkillOrigin{}
}

// skillDirsResolved 返回展开后的技能根目录列表。
func (s *SkillsService) skillDirsResolved() []string {
	out := []string{}
	for _, d := range s.skillDirsOf() {
		if p := expandSkillPath(d, homeDir()); p != "" {
			out = append(out, filepath.Clean(p))
		}
	}
	return out
}

// knownSkillFolder 校验 folder 是配置技能根目录下的实体目录且含 SKILL.md。
func (s *SkillsService) knownSkillFolder(folder string) error {
	if !filepath.IsAbs(folder) {
		return errSkillNotEntry
	}
	info, err := os.Lstat(folder)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errSkillNotEntry
	}
	ok := false
	for _, dir := range s.skillDirsResolved() {
		if filepath.Dir(folder) == dir {
			ok = true
			break
		}
	}
	if !ok {
		return errSkillNotEntry
	}
	md, err := os.Lstat(filepath.Join(folder, "SKILL.md"))
	if err != nil || !md.Mode().IsRegular() {
		return errSkillNotEntry
	}
	return nil
}

// ── GitHub 目录树 ────────────────────────────────────────────────────────────

func githubRequest(ctx context.Context, u string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "CachePal")
	if tok := os.Getenv("GITHUB_TOKEN"); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	return skillUpdateHTTP.Do(req)
}

// fetchGitHubTree 列出仓库全部文件夹的 tree 哈希与文件 mode。
func fetchGitHubTree(ctx context.Context, repo, ref string) (map[string]string, map[string]string, error) {
	if ref == "" {
		ref = "HEAD"
	}
	ctx, cancel := context.WithTimeout(ctx, skillListTimeout)
	defer cancel()
	u := fmt.Sprintf("%s/repos/%s/git/trees/%s?recursive=1", skillGitHubAPI, repo, url.PathEscape(ref))
	resp, err := githubRequest(ctx, u)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return nil, nil, errSkillNotFound
	case resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests:
		return nil, nil, errSkillRate
	case resp.StatusCode != http.StatusOK:
		return nil, nil, fmt.Errorf("github %d", resp.StatusCode)
	}
	var body struct {
		SHA  string `json:"sha"`
		Tree []struct {
			Path string `json:"path"`
			Type string `json:"type"`
			SHA  string `json:"sha"`
			Mode string `json:"mode"`
		} `json:"tree"`
		Truncated bool `json:"truncated"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(&body); err != nil {
		return nil, nil, err
	}
	out := map[string]string{"": body.SHA}
	modes := map[string]string{}
	for _, e := range body.Tree {
		if e.Type == "tree" {
			out[e.Path] = e.SHA
		} else if e.Type == "blob" && (e.Mode == "100644" || e.Mode == "100755") {
			modes[e.Path] = e.Mode
		}
	}
	if body.Truncated {
		out["\x00truncated"] = "1"
	}
	return out, modes, nil
}

// sourceModes 把仓库级文件 mode 表裁成技能相对路径的 mode 表。
func sourceModes(all map[string]string, o SkillOrigin) map[string]string {
	modes := map[string]string{}
	prefix := strings.Trim(o.Path, "/")
	if prefix != "" {
		prefix += "/"
	}
	for name, mode := range all {
		if strings.HasPrefix(name, prefix) {
			modes[strings.TrimPrefix(name, prefix)] = mode
		}
	}
	return modes
}

// ── 归档下载与安全解包 ────────────────────────────────────────────────────────

type skillArchive struct {
	root  string
	modes map[string]string
}

// extractedRepo 下载并解包仓库归档（按 repo@ref 缓存一次）。
func extractedRepo(ctx context.Context, repo, ref string, cache map[string]skillArchive) (skillArchive, error) {
	key := repo + "@" + ref
	if dir, ok := cache[key]; ok {
		return dir, nil
	}
	if ref == "" {
		ref = "HEAD"
	}
	tmp, err := os.MkdirTemp("", "cachepal-skill-")
	if err != nil {
		return skillArchive{}, err
	}
	u := fmt.Sprintf("%s/%s/tar.gz/%s", skillCodeload, repo, url.PathEscape(ref))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		os.RemoveAll(tmp)
		return skillArchive{}, err
	}
	req.Header.Set("User-Agent", "CachePal")
	resp, err := skillUpdateHTTP.Do(req)
	if err != nil {
		os.RemoveAll(tmp)
		return skillArchive{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		os.RemoveAll(tmp)
		return skillArchive{}, errSkillNotFound
	}
	if resp.StatusCode != http.StatusOK {
		os.RemoveAll(tmp)
		return skillArchive{}, fmt.Errorf("codeload %d", resp.StatusCode)
	}
	modes := map[string]string{}
	root, err := untarSkillArchive(io.LimitReader(resp.Body, skillArchiveLimit), filepath.Join(tmp, "x"), modes)
	if err != nil {
		os.RemoveAll(tmp)
		return skillArchive{}, err
	}
	arch := skillArchive{root: root, modes: modes}
	cache[key] = arch
	return arch, nil
}

// untarSkillArchive 安全解包 GitHub 归档：拒绝越界路径、出界软链与特殊文件，
// 返回仓库顶层目录，并把各文件的 git mode 记入 modes。
func untarSkillArchive(r io.Reader, dest string, modes map[string]string) (string, error) {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return "", err
	}
	defer gz.Close()
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return "", err
	}
	tr := tar.NewReader(gz)
	top := ""
	links := map[string]bool{}
	var written int64
	entries := 0
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
		if h.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		if entries++; entries > skillEntryLimit {
			return "", errSkillTooMany
		}
		name := path.Clean(h.Name)
		if path.IsAbs(name) || name == ".." || strings.HasPrefix(name, "../") {
			return "", fmt.Errorf("unsafe path %q", h.Name)
		}
		first := strings.SplitN(name, "/", 2)[0]
		if top == "" {
			top = first
		} else if first != top {
			return "", fmt.Errorf("unexpected entry %q", h.Name)
		}
		for dir := path.Dir(name); dir != "."; dir = path.Dir(dir) {
			if links[dir] {
				return "", fmt.Errorf("entry %q is under a link", h.Name)
			}
		}
		target := filepath.Join(dest, filepath.FromSlash(name))
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return "", err
			}
		case tar.TypeReg:
			if h.Size > skillUnpackLimit-written {
				return "", errSkillTooLarge
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return "", err
			}
			if modes != nil {
				rel := strings.TrimPrefix(name, top+"/")
				modes[rel] = "100644"
				if h.Mode&0o111 != 0 {
					modes[rel] = "100755"
				}
			}
			mode := os.FileMode(0o644)
			if h.Mode&0o111 != 0 {
				mode = 0o755
			}
			f, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
			if err != nil {
				return "", err
			}
			n, err := io.Copy(f, io.LimitReader(tr, skillUnpackLimit-written+1))
			f.Close()
			if err != nil {
				return "", err
			}
			if written += n; written > skillUnpackLimit {
				return "", errSkillTooLarge
			}
		case tar.TypeSymlink:
			link := path.Clean(path.Join(path.Dir(name), h.Linkname))
			if path.IsAbs(h.Linkname) || link == ".." || strings.HasPrefix(link, "../") {
				return "", fmt.Errorf("unsafe link %q", h.Name)
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return "", err
			}
			if err := os.Symlink(h.Linkname, target); err != nil {
				return "", err
			}
			links[name] = true
		default:
			return "", fmt.Errorf("unsupported entry %q", h.Name)
		}
	}
	if top == "" {
		return "", errors.New("empty archive")
	}
	return filepath.Join(dest, top), nil
}

// copySkillTree 复制目录，保留软链与可执行位。
func copySkillTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dst, rel)
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			l, err := os.Readlink(p)
			if err != nil {
				return err
			}
			return os.Symlink(l, target)
		case info.IsDir():
			return os.MkdirAll(target, 0o755)
		default:
			in, err := os.Open(p)
			if err != nil {
				return err
			}
			defer in.Close()
			mode := os.FileMode(0o644)
			if info.Mode()&0o111 != 0 {
				mode = 0o755
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
			if err != nil {
				return err
			}
			_, err = io.Copy(out, in)
			if cerr := out.Close(); err == nil {
				err = cerr
			}
			return err
		}
	})
}

// verifiedSkillArchive 下载归档并校验技能子树的哈希与期望一致。
func verifiedSkillArchive(ctx context.Context, o SkillOrigin, expected string, archives map[string]skillArchive) (string, map[string]string, string, error) {
	arch, err := extractedRepo(ctx, o.Repo, o.Ref, archives)
	if err != nil {
		return "", nil, "", err
	}
	src := filepath.Join(arch.root, filepath.FromSlash(o.Path))
	modes := map[string]string{}
	for name, mode := range arch.modes {
		rel, err := filepath.Rel(src, filepath.Join(arch.root, filepath.FromSlash(name)))
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			modes[filepath.ToSlash(rel)] = mode
		}
	}
	got, err := gitTreeHash(src, modes)
	if err != nil {
		return "", nil, "", errSkillNotFound
	}
	if got != expected {
		return "", nil, "", errSkillMismatch
	}
	return src, modes, got, nil
}

// swapSkillFolder 把 src 的内容交换到 folder：先复制到同级 staging/new，
// validate 通过后 folder 移入 staging 备份、staging/new 换名到 folder；
// 失败回滚，成功后删除备份（升级前已有版本历史快照兜底）。
func swapSkillFolder(folder, src string, validate func() error) error {
	original, err := os.Lstat(folder)
	if err != nil || !original.IsDir() {
		return errSkillChanged
	}
	staging, err := os.MkdirTemp(filepath.Dir(folder), ".cachepal-skill-update-")
	if err != nil {
		return err
	}
	removeStaging := true
	defer func() {
		if removeStaging {
			_ = os.RemoveAll(staging)
		}
	}()
	newDir := filepath.Join(staging, "new")
	if err := os.MkdirAll(newDir, 0o755); err != nil {
		return err
	}
	if err := copySkillTree(src, newDir); err != nil {
		return err
	}
	if validate != nil {
		if err := validate(); err != nil {
			return err
		}
	}
	backup := filepath.Join(staging, filepath.Base(folder))
	if err := os.Rename(folder, backup); err != nil {
		return err
	}
	if err := os.Rename(newDir, folder); err != nil {
		if rb := os.Rename(backup, folder); rb != nil {
			return errors.Join(err, rb)
		}
		return err
	}
	_ = os.RemoveAll(backup)
	removeStaging = false
	return nil
}

// ── 检查更新 ─────────────────────────────────────────────────────────────────

// ListSkillOrigins 报告有来源的技能（不访问网络）。
func (s *SkillsService) ListSkillOrigins() []SkillUpdate {
	return s.checkSkillUpdates(context.Background(), false)
}

// CheckSkillUpdates 对有来源的技能与上游做比对（GitHub 目录树各列一次）。
func (s *SkillsService) CheckSkillUpdates() []SkillUpdate {
	if err := s.skillsEnabled(); err != nil {
		return []SkillUpdate{}
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.checkCancelMu.Lock()
	s.checkCancel = cancel
	s.checkCancelMu.Unlock()
	defer func() {
		cancel()
		s.checkCancelMu.Lock()
		s.checkCancel = nil
		s.checkCancelMu.Unlock()
	}()
	return s.checkSkillUpdates(ctx, true)
}

func (s *SkillsService) checkSkillUpdates(ctx context.Context, online bool) []SkillUpdate {
	out := []SkillUpdate{}
	s.mu.Lock()
	sum := s.lastSummary
	s.mu.Unlock()
	if sum == nil {
		return out
	}
	type job struct {
		folder, name string
		origin       SkillOrigin
	}
	var jobs []job
	seen := map[string]bool{}
	for _, si := range sum.Skills {
		if si.Link || seen[si.Path] {
			continue
		}
		seen[si.Path] = true
		if err := s.knownSkillFolder(si.Path); err != nil {
			continue
		}
		o := s.skillOriginOf(ctx, si.Path, si.Name)
		if o.Repo == "" && o.Kind != originSkillGit {
			continue
		}
		jobs = append(jobs, job{si.Path, si.Name, o})
	}
	sort.Slice(jobs, func(i, j int) bool { return jobs[i].folder < jobs[j].folder })
	cache := &skillTreeCache{trees: map[string]*skillGitHubTree{}}
	results := make([]SkillUpdate, len(jobs))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	now := time.Now().Unix()
	for i, j := range jobs {
		wg.Add(1)
		go func(i int, j job) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-sem }()
			if ctx.Err() != nil {
				return
			}
			results[i] = checkOneSkill(ctx, j.folder, j.name, j.origin, cache, online, now)
		}(i, j)
	}
	wg.Wait()
	// 用户中断：丢弃本次结果，不覆盖上次列表。
	if ctx.Err() != nil {
		return []SkillUpdate{}
	}
	for _, u := range results {
		out = append(out, u)
	}
	return out
}

// checkOneSkill 比对单个文件夹：本地树哈希 vs 安装时哈希（modified）vs 上游哈希（status）。
func checkOneSkill(ctx context.Context, folder, name string, o SkillOrigin, cache *skillTreeCache, online bool, now int64) SkillUpdate {
	u := SkillUpdate{Path: folder, Name: name, Origin: o, Status: "unknown"}
	var modes map[string]string
	var tree map[string]string
	if o.Kind != originSkillGit && o.Repo != "" && online {
		if listed, err := cache.get(ctx, o.Repo, o.Ref); err == nil {
			tree = listed
			modes = sourceModes(cache.sourceAll(o.Repo, o.Ref), o)
		}
	}
	local, err := gitTreeHash(folder, modes)
	if err != nil {
		u.Status, u.Error = "error", err.Error()
		return u
	}
	u.Local = local
	if o.Tree != "" {
		u.Modified = local != o.Tree
	}
	if !online {
		return u
	}
	u.CheckedAt = now
	if o.Kind == originSkillGit {
		return checkSkillGit(ctx, u)
	}
	if o.Repo == "" {
		return u
	}
	if tree == nil {
		tree, err = cache.get(ctx, o.Repo, o.Ref)
		if err != nil {
			u.Status, u.Error = "error", err.Error()
			return u
		}
	}
	remote, ok := tree[o.Path]
	if !ok {
		if tree["\x00truncated"] != "" {
			u.Status, u.Error = "error", "truncated"
		} else {
			u.Status = "missing"
		}
		return u
	}
	u.Remote = remote
	if remote == local {
		u.Status, u.Modified = "current", false
		return u
	}
	base := o.Tree
	if base == "" {
		base = local
	}
	if remote == base {
		u.Status = "current"
	} else {
		u.Status = "update"
	}
	return u
}

// checkSkillGit 只问远端（git ls-remote），不动工作区。
func checkSkillGit(ctx context.Context, u SkillUpdate) SkillUpdate {
	dir := u.Path
	if out, err := skillGit(ctx, dir, "status", "--porcelain"); err == nil && strings.TrimSpace(string(out)) != "" {
		u.Modified = true
	}
	head, err := skillGit(ctx, dir, "rev-parse", "HEAD")
	if err != nil {
		u.Status, u.Error = "error", firstGitLine(head, err)
		return u
	}
	ref := "HEAD"
	if b, err := skillGit(ctx, dir, "rev-parse", "--abbrev-ref", "@{upstream}"); err == nil {
		if _, br, ok := strings.Cut(strings.TrimSpace(string(b)), "/"); ok {
			ref = "refs/heads/" + br
		}
	}
	out, err := skillGit(ctx, dir, "ls-remote", "origin", ref)
	if err != nil {
		u.Status, u.Error = "error", firstGitLine(out, err)
		return u
	}
	fields := strings.Fields(string(out))
	if len(fields) == 0 {
		u.Status = "missing"
		return u
	}
	u.Remote = fields[0]
	if strings.TrimSpace(string(head)) == u.Remote {
		u.Status = "current"
	} else {
		u.Status = "update"
	}
	return u
}

func firstGitLine(out []byte, err error) string {
	s := strings.TrimSpace(string(out))
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if s == "" && err != nil {
		s = err.Error()
	}
	return s
}

// UpgradeSkills 升级请求的文件夹到其来源。升级前先快照到版本历史；有本地
// 改动时仅 Force 才覆盖。归档按仓库缓存一次。
func (s *SkillsService) UpgradeSkills(reqs []SkillUpgradeRequest) []SkillUpgradeResult {
	if err := s.skillsEnabled(); err != nil {
		return []SkillUpgradeResult{{Error: err.Error()}}
	}
	results := []SkillUpgradeResult{}
	archives := map[string]skillArchive{}
	defer func() {
		for _, a := range archives {
			os.RemoveAll(filepath.Dir(a.root))
		}
	}()
	cache := &skillTreeCache{trees: map[string]*skillGitHubTree{}}
	ctx := context.Background()
	for _, r := range reqs {
		res := SkillUpgradeResult{Path: r.Path}
		if err := s.upgradeOne(ctx, r, cache, archives); err != nil {
			res.Error = err.Error()
		}
		results = append(results, res)
	}
	return results
}

func (s *SkillsService) upgradeOne(ctx context.Context, r SkillUpgradeRequest, cache *skillTreeCache, archives map[string]skillArchive) error {
	folder := filepath.Clean(r.Path)
	if err := s.knownSkillFolder(folder); err != nil {
		return err
	}
	o := s.skillOriginOf(ctx, folder, filepath.Base(folder))
	if o.Repo == "" && o.Kind != originSkillGit {
		return errSkillNoOrigin
	}
	u := checkOneSkill(ctx, folder, filepath.Base(folder), o, cache, true, time.Now().Unix())
	if u.Status == "error" {
		return errors.New(u.Error)
	}
	if u.Status == "missing" {
		return errSkillNotFound
	}
	if u.Modified && !r.Force {
		return errSkillModified
	}
	if u.Status == "current" && !u.Modified {
		return nil
	}
	if o.Kind == originSkillGit {
		return upgradeSkillGit(ctx, folder, r.Force)
	}
	src, modes, got, err := verifiedSkillArchive(ctx, o, u.Remote, archives)
	if err != nil {
		return err
	}
	err = swapSkillFolder(folder, src, func() error {
		// 交换前把当前内容快照进版本历史（失败则放弃升级）。
		if _, e := createSkillVersion(ctx, folder, "upgrade", o); e != nil {
			return e
		}
		// 文件夹可能在下载期间被改动：复核本地哈希。
		local, e := gitTreeHash(folder)
		if e != nil {
			return e
		}
		if local != u.Local {
			return errSkillChanged
		}
		return nil
	})
	if err != nil {
		return err
	}
	o.Tree = got
	o.Kind = originCachepal
	if runtime.GOOS != "windows" {
		modes = nil
	}
	if err := saveSkillRecord(folder, skillRecord{Origin: o, UpdatedAt: time.Now().Unix(), Modes: modes}); err != nil {
		return errors.Join(errors.New("installed-source-not-saved"), err)
	}
	return nil
}

// upgradeSkillGit fetch 后 ff-only 快进；Force 先 stash 保存本地改动。
func upgradeSkillGit(ctx context.Context, dir string, force bool) error {
	if out, err := skillGit(ctx, dir, "fetch", "--quiet", "origin"); err != nil {
		return errors.New(firstGitLine(out, err))
	}
	if force {
		if out, err := skillGit(ctx, dir, "stash", "push", "--include-untracked", "-m", "CachePal: before upgrade"); err != nil {
			return errors.New(firstGitLine(out, err))
		}
	}
	if out, err := skillGit(ctx, dir, "merge", "--ff-only", "@{upstream}"); err != nil {
		return errors.New(firstGitLine(out, err))
	}
	return nil
}

// ── 目录树缓存 ───────────────────────────────────────────────────────────────

type skillGitHubTree struct {
	sha   map[string]string
	modes map[string]string
	err   error
	ready chan struct{}
}

type skillTreeCache struct {
	mu    sync.Mutex
	trees map[string]*skillGitHubTree
}

func (tc *skillTreeCache) get(ctx context.Context, repo, ref string) (map[string]string, error) {
	key := repo + "@" + ref
	tc.mu.Lock()
	t, ok := tc.trees[key]
	if !ok {
		t = &skillGitHubTree{ready: make(chan struct{})}
		tc.trees[key] = t
		tc.mu.Unlock()
		t.sha, t.modes, t.err = fetchGitHubTree(ctx, repo, ref)
		close(t.ready)
	} else {
		tc.mu.Unlock()
		<-t.ready
	}
	return t.sha, t.err
}

func (tc *skillTreeCache) sourceAll(repo, ref string) map[string]string {
	tc.mu.Lock()
	defer tc.mu.Unlock()
	if t, ok := tc.trees[repo+"@"+ref]; ok {
		return t.modes
	}
	return nil
}

// ── 添加技能（目录）────────────────────────────────────────────────────────────

var (
	skillOwnerRe      = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})$`)
	maxCatalogEntries = 300
)

// SkillInstallTargetDTO 是一个可安装的技能根目录。
type SkillInstallTargetDTO struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// ListSkillInstallTargets 列出设置中的技能根目录（含尚不存在的）。
func (s *SkillsService) ListSkillInstallTargets() []SkillInstallTargetDTO {
	out := []SkillInstallTargetDTO{}
	for _, dir := range s.skillDirsOf() {
		p := expandSkillPath(dir, homeDir())
		if p == "" {
			continue
		}
		out = append(out, SkillInstallTargetDTO{Name: dirLabelOf(dir), Path: filepath.Clean(p)})
	}
	return out
}

// dirLabelOf 目录名 → 展示名（~/.claude/skills → Claude）。
func dirLabelOf(dir string) string {
	seg := strings.Split(filepath.ToSlash(dir), "/")
	for i, name := range seg {
		if name == "skills" && i > 0 {
			return seg[i-1]
		}
	}
	return dir
}

func catalogRepo(value string) (string, error) {
	value = strings.TrimSpace(value)
	if strings.Contains(value, "://") {
		u, err := url.Parse(value)
		if err != nil || u.Scheme != "https" || !strings.EqualFold(u.Host, "github.com") || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawPath != "" {
			return "", errInvalidRepo
		}
		value = strings.TrimSuffix(strings.TrimPrefix(u.Path, "/"), "/")
	}
	owner, repo, ok := strings.Cut(strings.TrimSuffix(value, ".git"), "/")
	if !ok || !skillOwnerRe.MatchString(owner) || !skillRepoNameRe.MatchString(repo) || repo == "." || repo == ".." {
		return "", errInvalidRepo
	}
	return owner + "/" + repo, nil
}

func catalogRef(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "HEAD" {
		return "", nil
	}
	if len(value) > 200 || strings.HasPrefix(value, "-") || strings.Contains(value, "..") || strings.Contains(value, "@{") || strings.ContainsAny(value, "~^:?*[\\") || strings.ContainsFunc(value, unicode.IsControl) || strings.ContainsFunc(value, unicode.IsSpace) || strings.HasSuffix(value, ".") {
		return "", errInvalidRef
	}
	if value != "" {
		for _, part := range strings.Split(value, "/") {
			if part == "" || strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".lock") {
				return "", errInvalidRef
			}
		}
	}
	return value, nil
}

func catalogRelativePath(value string) error {
	if value == "" {
		return nil
	}
	if len(value) > 2000 || strings.ContainsAny(value, `\:`) || strings.ContainsFunc(value, unicode.IsControl) {
		return errInvalidSkillPath
	}
	for _, part := range strings.Split(value, "/") {
		if part == "" || strings.HasPrefix(part, ".") {
			return errInvalidSkillPath
		}
	}
	return nil
}

func catalogCoordinates(repo, ref, dir string) (SkillOrigin, error) {
	repo, err := catalogRepo(repo)
	if err != nil {
		return SkillOrigin{}, err
	}
	ref, err = catalogRef(ref)
	if err != nil {
		return SkillOrigin{}, err
	}
	dir = strings.TrimSpace(dir)
	if err := catalogRelativePath(dir); err != nil {
		return SkillOrigin{}, err
	}
	return SkillOrigin{Kind: originCachepal, Repo: repo, Ref: ref, Path: dir}, nil
}

func catalogSkillName(origin SkillOrigin) string {
	if origin.Path != "" {
		return path.Base(origin.Path)
	}
	return path.Base(origin.Repo)
}

func catalogNameOK(name string) bool {
	if name == "" || len(name) > 200 || strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".") || strings.TrimSpace(name) != name || strings.ContainsAny(name, `/\:<>|?*"`) || strings.ContainsFunc(name, unicode.IsControl) {
		return false
	}
	return true
}

// SkillCatalogEntryDTO 是仓库里一个可安装的技能目录。
type SkillCatalogEntryDTO struct {
	Name      string      `json:"name"`
	Origin    SkillOrigin `json:"origin"`
	Installed []string    `json:"installed"` // 已装到哪些根目录（展示名）
	SameName  []string    `json:"sameName"`  // 有同名技能的根目录
}

// SkillDiscoveryEntryDTO 是 skills.sh 的搜索结果。
type SkillDiscoveryEntryDTO struct {
	Name      string   `json:"name"`
	Slug      string   `json:"slug"`
	Repo      string   `json:"repo"`
	Installs  int      `json:"installs"`
	Installed []string `json:"installed"`
	SameName  []string `json:"sameName"`
}

// catalogMatches 用当前清单标注某个技能名的安装情况。
func (s *SkillsService) catalogMatches(name string, origin SkillOrigin, exact bool) (installed, sameName []string) {
	known, collisions := map[string]bool{}, map[string]bool{}
	records := loadSkillRecords()
	s.mu.Lock()
	sum := s.lastSummary
	s.mu.Unlock()
	if sum != nil {
		for _, si := range sum.Skills {
			recOrigin := records[si.Path].Origin
			sameRepo := recOrigin.Repo != "" && strings.EqualFold(recOrigin.Repo, origin.Repo)
			sameSource := sameRepo && recOrigin.Path == origin.Path && recOrigin.Ref == origin.Ref
			if !exact {
				sameSource = sameRepo && (strings.EqualFold(catalogSkillName(recOrigin), name) ||
					strings.EqualFold(si.Name, name) && recOrigin.Path == "")
			}
			label := dirLabelOf(si.Dir)
			switch {
			case sameSource:
				known[label] = true
			case strings.EqualFold(si.Name, name):
				collisions[label] = true
			}
		}
	}
	installed, sameName = []string{}, []string{}
	for _, t := range s.ListSkillInstallTargets() {
		if known[t.Name] {
			installed = append(installed, t.Name)
		}
		if collisions[t.Name] {
			sameName = append(sameName, t.Name)
		}
	}
	return installed, sameName
}

// BrowseSkillRepository 浏览 GitHub 仓库中含 SKILL.md 的技能目录（只列目录树，不下载执行）。
func (s *SkillsService) BrowseSkillRepository(repo, ref, subdir string) ([]SkillCatalogEntryDTO, error) {
	if err := s.skillsEnabled(); err != nil {
		return nil, err
	}
	origin, err := catalogCoordinates(repo, ref, subdir)
	if err != nil {
		return nil, err
	}
	trees, modes, err := fetchGitHubTree(context.Background(), origin.Repo, origin.Ref)
	if err != nil {
		return nil, err
	}
	if trees["\x00truncated"] != "" {
		return nil, errTruncated
	}
	out := []SkillCatalogEntryDTO{}
	for file := range modes {
		if path.Base(file) != "SKILL.md" {
			continue
		}
		entry := origin
		entry.Path = path.Dir(file)
		if entry.Path == "." {
			entry.Path = ""
		}
		if sub := origin.Path; sub != "" && entry.Path != sub && !strings.HasPrefix(entry.Path, sub+"/") {
			continue
		}
		entry.Tree = trees[entry.Path]
		name := catalogSkillName(entry)
		if entry.Tree == "" || catalogRelativePath(entry.Path) != nil || !catalogNameOK(name) {
			continue
		}
		installed, sameName := s.catalogMatches(name, entry, true)
		out = append(out, SkillCatalogEntryDTO{Name: name, Origin: entry, Installed: installed, SameName: sameName})
		if len(out) > maxCatalogEntries {
			return nil, errTooManySkills
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Origin.Path < out[j].Origin.Path })
	return out, nil
}

// SearchSkillCatalog 搜索 skills.sh 并标注本地安装情况。
func (s *SkillsService) SearchSkillCatalog(query string) ([]SkillDiscoveryEntryDTO, error) {
	if err := s.skillsEnabled(); err != nil {
		return nil, err
	}
	query = strings.TrimSpace(query)
	if len(query) < 2 || len(query) > 200 {
		return nil, errInvalidQuery
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	params := url.Values{"q": {query}, "limit": {"30"}}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://skills.sh/api/search?"+params.Encode(), nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("User-Agent", "CachePal")
	response, err := skillUpdateHTTP.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("skills.sh HTTP %d", response.StatusCode)
	}
	var payload struct {
		Skills []struct {
			Name     string `json:"name"`
			Slug     string `json:"skillId"`
			Source   string `json:"source"`
			Installs int    `json:"installs"`
		} `json:"skills"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&payload); err != nil {
		return nil, err
	}
	out := []SkillDiscoveryEntryDTO{}
	seen := map[string]bool{}
	for _, entry := range payload.Skills {
		repo, err := catalogRepo(entry.Source)
		key := strings.ToLower(repo + "/" + entry.Slug)
		if err != nil || !catalogNameOK(entry.Slug) || seen[key] {
			continue
		}
		seen[key] = true
		name := strings.TrimSpace(entry.Name)
		if name == "" || len(name) > 200 || strings.ContainsFunc(name, unicode.IsControl) {
			name = entry.Slug
		}
		installed, sameName := s.catalogMatches(entry.Slug, SkillOrigin{Repo: repo}, false)
		out = append(out, SkillDiscoveryEntryDTO{Name: name, Repo: repo, Slug: entry.Slug, Installs: entry.Installs, Installed: installed, SameName: sameName})
		if len(out) == 30 {
			break
		}
	}
	return out, nil
}

// SkillCatalogInstallResultDTO 报告一个目标目录的安装结果。
type SkillCatalogInstallResultDTO struct {
	Dir   string `json:"dir"`
	Path  string `json:"path"`
	Error string `json:"error,omitempty"`
}

// catalogExpected 校验所选来源在当前目录树里仍存在，取其哈希与文件 mode。
func catalogExpected(ctx context.Context, chosen SkillOrigin) (SkillOrigin, map[string]string, error) {
	origin, err := catalogCoordinates(chosen.Repo, chosen.Ref, chosen.Path)
	if err != nil {
		return SkillOrigin{}, nil, err
	}
	trees, modes, err := fetchGitHubTree(ctx, origin.Repo, origin.Ref)
	if err != nil {
		return SkillOrigin{}, nil, err
	}
	origin.Tree = trees[origin.Path]
	if origin.Tree == "" || modes[path.Join(origin.Path, "SKILL.md")] == "" || !catalogNameOK(catalogSkillName(origin)) {
		return SkillOrigin{}, nil, errSkillNotFound
	}
	if chosen.Tree == "" || chosen.Tree != origin.Tree {
		return SkillOrigin{}, nil, errSkillMismatch
	}
	relativeModes := map[string]string{}
	prefix := origin.Path
	if prefix != "" {
		prefix += "/"
	}
	for file, mode := range modes {
		if strings.HasPrefix(file, prefix) {
			relativeModes[strings.TrimPrefix(file, prefix)] = mode
		}
	}
	return origin, relativeModes, nil
}

// checkCatalogCopy 校验技能目录内容：必须有 SKILL.md；拒绝 .git、特殊文件
// 与出界软链。
func checkCatalogCopy(source string, allowLinks bool) error {
	info, err := os.Lstat(source)
	if err != nil || !info.IsDir() {
		return errSkillNotEntry
	}
	if md, err := os.Lstat(filepath.Join(source, "SKILL.md")); err != nil || !md.Mode().IsRegular() {
		return errSkillNotEntry
	}
	return filepath.WalkDir(source, func(p string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if p == source {
			return nil
		}
		if strings.EqualFold(entry.Name(), ".git") {
			return errSkillNotEntry
		}
		if entry.Type()&os.ModeSymlink == 0 {
			if entry.Type() != 0 && !entry.IsDir() {
				return errSkillNotEntry
			}
			return nil
		}
		if !allowLinks {
			return errSkillNotEntry
		}
		target, err := os.Readlink(p)
		if err != nil {
			return err
		}
		if filepath.IsAbs(target) {
			return errSkillNotEntry
		}
		resolved, err := filepath.EvalSymlinks(p)
		if err != nil || !withinPath(resolved, source) {
			return errSkillNotEntry
		}
		return nil
	})
}

// InstallCatalogSkill 把选中的、校验过的技能树安装到所选技能根目录。
func (s *SkillsService) InstallCatalogSkill(chosen SkillOrigin, dirs []string) ([]SkillCatalogInstallResultDTO, error) {
	if err := s.skillsEnabled(); err != nil {
		return nil, err
	}
	targets := s.ListSkillInstallTargets()
	chosenSet := map[string]bool{}
	for _, d := range dirs {
		chosenSet[filepath.Clean(d)] = true
	}
	var roots []SkillInstallTargetDTO
	for _, t := range targets {
		if chosenSet[t.Path] {
			roots = append(roots, t)
		}
	}
	if len(roots) == 0 {
		return nil, errInvalidTarget
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	origin, _, err := catalogExpected(ctx, chosen)
	if err != nil {
		return nil, err
	}
	archives := map[string]skillArchive{}
	defer func() {
		for _, a := range archives {
			os.RemoveAll(filepath.Dir(a.root))
		}
	}()
	arch, err := extractedRepo(ctx, origin.Repo, origin.Ref, archives)
	if err != nil {
		return nil, err
	}
	source := filepath.Join(arch.root, filepath.FromSlash(origin.Path))
	if _, err := filepath.EvalSymlinks(source); err != nil {
		return nil, errSkillNotEntry
	}
	if err := checkCatalogCopy(source, true); err != nil {
		return nil, err
	}
	src, modes, got, err := verifiedSkillArchive(ctx, origin, origin.Tree, archives)
	if err != nil {
		return nil, err
	}
	name := catalogSkillName(origin)
	out := []SkillCatalogInstallResultDTO{}
	for _, root := range roots {
		result := SkillCatalogInstallResultDTO{Dir: root.Name, Path: filepath.Join(root.Path, name)}
		if err := s.installCatalogCopy(src, name, origin, modes, got, root, &result); err != nil {
			result.Error = err.Error()
		}
		out = append(out, result)
	}
	return out, nil
}

func (s *SkillsService) installCatalogCopy(src, name string, origin SkillOrigin, modes map[string]string, tree string, root SkillInstallTargetDTO, result *SkillCatalogInstallResultDTO) error {
	if err := os.MkdirAll(root.Path, 0o755); err != nil {
		return err
	}
	dest := filepath.Join(root.Path, name)
	result.Path = dest
	if _, err := os.Lstat(dest); err == nil {
		return errDestExists
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	staging, err := os.MkdirTemp(root.Path, ".cachepal-skill-install-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	prepared := filepath.Join(staging, name)
	if err := copySkillTree(src, prepared); err != nil {
		return err
	}
	if err := checkCatalogCopy(prepared, false); err != nil {
		return err
	}
	if tree != "" {
		h, err := gitTreeHash(prepared, modes)
		if err != nil {
			return err
		}
		if h != tree {
			return errSkillMismatch
		}
	}
	if err := os.Rename(prepared, dest); err != nil {
		return err
	}
	if runtime.GOOS != "windows" {
		modes = nil
	}
	if err := saveSkillRecord(dest, skillRecord{Origin: origin, UpdatedAt: time.Now().Unix(), Modes: modes}); err != nil {
		return errors.Join(errors.New("installed-source-not-saved"), err)
	}
	return nil
}

// BindCatalogSkillSource 给现有技能目录绑定并校验上游来源（内容保持原样）。
func (s *SkillsService) BindCatalogSkillSource(folder string, chosen SkillOrigin) (SkillUpdate, error) {
	if err := s.skillsEnabled(); err != nil {
		return SkillUpdate{}, err
	}
	folder = filepath.Clean(folder)
	if err := s.knownSkillFolder(folder); err != nil {
		return SkillUpdate{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), skillListTimeout)
	defer cancel()
	origin, modes, err := catalogExpected(ctx, chosen)
	if err != nil {
		return SkillUpdate{}, err
	}
	if _, err := os.Lstat(filepath.Join(folder, ".git")); !errors.Is(err, os.ErrNotExist) {
		return SkillUpdate{}, errGitOwned
	}
	local, err := gitTreeHash(folder, modes)
	if err != nil {
		return SkillUpdate{}, err
	}
	if runtime.GOOS != "windows" {
		modes = nil
	}
	if err := saveSkillRecord(folder, skillRecord{Origin: origin, Modes: modes, UpdatedAt: time.Now().Unix()}); err != nil {
		return SkillUpdate{}, err
	}
	u := SkillUpdate{Path: folder, Name: filepath.Base(folder), Origin: origin, Local: local, Remote: origin.Tree, Status: "current", CheckedAt: time.Now().Unix()}
	if local != origin.Tree {
		u.Status, u.Modified = "update", true
	}
	return u, nil
}
