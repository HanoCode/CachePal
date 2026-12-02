package sessionsync

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/HanoCode/CachePal/internal/core/sessions"
)

// ActiveWindow 内被写过的会话视为可能仍在运行，推送与覆盖都跳过。
// （同 magpie manage.go 的约定。）
const ActiveWindow = time.Minute

// StoreName 是目标目录下的同步子目录名。
const StoreName = "CachePalSessions"

// ManifestName / PackExt 是索引与加密包的文件名约定。
const (
	ManifestName = "manifest.json"
	PackExt      = ".cspack"
	entryName    = "entry.json" // 包内元数据文件的固定名
)

// AllowedPrefixes 限定拉取可写回的目录前缀（home 相对路径）。
// 与 sessions.Discover 覆盖的文件型 agent 保持一致；拉取不得写出该范围之外。
var AllowedPrefixes = []string{
	".claude/", ".codex/",
	".workbuddy/", ".qoder/", ".workbuddy-ai/", ".codebuddy/",
}

// Config 是同步配置，存于 ~/.cachepal/sync.json（0600），
// 不进 0644 的 settings.json——口令不得放宽权限。
type Config struct {
	SchemaVersion int    `json:"schemaVersion"`
	Target        string `json:"target"`     // 同步根目录（同步盘路径）
	Passphrase    string `json:"passphrase"` // 加密口令
}

// ErrNotConfigured 表示尚未配置同步目录或口令。
var ErrNotConfigured = errors.New("session sync is not configured")

func configPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".cachepal", "sync.json"), nil
}

// LoadConfig 读取同步配置。文件缺失或字段不全返回 ErrNotConfigured。
func LoadConfig() (Config, error) {
	p, err := configPath()
	if err != nil {
		return Config{}, err
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			return Config{}, ErrNotConfigured
		}
		return Config{}, err
	}
	var c Config
	if err := json.Unmarshal(raw, &c); err != nil {
		return Config{}, err
	}
	if c.Target == "" || c.Passphrase == "" {
		return Config{}, ErrNotConfigured
	}
	return c, nil
}

// SaveConfig 原子写入配置并收紧到 0600。
func SaveConfig(c Config) error {
	if c.Target == "" || c.Passphrase == "" {
		return ErrNotConfigured
	}
	p, err := configPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	c.SchemaVersion = 1
	raw, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, p); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Chmod(p, 0o600)
}

// RemoteSession 是共享索引里的一条会话记录。
type RemoteSession struct {
	ID           string `json:"id"`
	Agent        string `json:"agent"`
	Project      string `json:"project"`
	Title        string `json:"title,omitempty"`
	MessageCount int    `json:"messageCount"`
	SizeBytes    int64  `json:"sizeBytes"`
	LastUsed     string `json:"lastUsed"`   // 打包时会话的最后活跃时间（RFC3339）
	PackagedAt   string `json:"packagedAt"` // 本条记录写入时间（RFC3339）
	Device       string `json:"device"`
	File         string `json:"file"`     // 包在 Store 内的相对路径，如 claude/<id>.cspack
	Checksum     string `json:"checksum"` // 解密后明文 tar.gz 的 SHA-256
}

// Manifest 是共享索引。SchemaVersion 升级时旧实现拒绝读写。
type Manifest struct {
	SchemaVersion int             `json:"schemaVersion"`
	UpdatedAt     string          `json:"updatedAt"`
	Sessions      []RemoteSession `json:"sessions"`
}

// PushResult / PullResult 汇总一次操作，字段全部供 UI 展示。
type PushResult struct {
	Pushed    []string `json:"pushed"`
	Skipped   []string `json:"skipped"`
	Conflicts []string `json:"conflicts"`
	Errors    []string `json:"errors"`
}

type PullResult struct {
	Restored []string `json:"restored"`
	Skipped  []string `json:"skipped"`
	Errors   []string `json:"errors"`
}

func storeDir(target string) string     { return filepath.Join(target, StoreName) }
func manifestPath(target string) string { return filepath.Join(storeDir(target), ManifestName) }

func loadManifest(target string) (*Manifest, error) {
	raw, err := os.ReadFile(manifestPath(target))
	if err != nil {
		if os.IsNotExist(err) {
			return &Manifest{SchemaVersion: 1}, nil
		}
		return nil, err
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("manifest corrupt: %w", err)
	}
	if m.SchemaVersion != 1 {
		return nil, fmt.Errorf("unsupported manifest schema %d", m.SchemaVersion)
	}
	return &m, nil
}

func saveManifest(target string, m *Manifest) error {
	if err := os.MkdirAll(storeDir(target), 0o700); err != nil {
		return err
	}
	m.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(manifestPath(target), 0o600, func(tmp string) error {
		return os.WriteFile(tmp, raw, 0o600)
	})
}

func (m *Manifest) find(id string) *RemoteSession {
	for i := range m.Sessions {
		if m.Sessions[i].ID == id {
			return &m.Sessions[i]
		}
	}
	return nil
}

// writeFileAtomic 以临时文件+改名写 dst。
func writeFileAtomic(dst string, perm os.FileMode, fn func(tmp string) error) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	tmp := dst + ".tmp"
	if err := fn(tmp); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Chmod(dst, perm)
}

// packSession 把一个会话的 transcript+sidecar 打包为 tar 写入 w
// （调用方负责 gzip）。包内 layout：entry.json（元数据）+ 各文件的
// home 相对路径。
func packSession(home string, s sessions.Info, w io.Writer) error {
	tw := tar.NewWriter(w)

	type fileRec struct {
		Path string `json:"path"`
		Role string `json:"role"`
	}
	entry := struct {
		SchemaVersion int       `json:"schemaVersion"`
		ID            string    `json:"id"`
		Agent         string    `json:"agent"`
		Project       string    `json:"project"`
		MessageCount  int       `json:"messageCount"`
		LastUsed      time.Time `json:"lastUsed"`
		Files         []fileRec `json:"files"`
	}{SchemaVersion: 1, ID: s.ID, Agent: s.Agent, Project: s.Project,
		MessageCount: s.MessageCount, LastUsed: s.LastUsed}

	// 收集并去重文件；缺失的 sidecar 容忍（跳过）。
	seen := map[string]bool{}
	var files []fileRec
	for _, a := range s.Artifacts {
		werr := filepath.WalkDir(a.Path, func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			rel, rerr := filepath.Rel(home, p)
			if rerr != nil || !allowedRel(rel) {
				return fmt.Errorf("path outside allowed roots: %s", p)
			}
			if seen[rel] {
				return nil
			}
			seen[rel] = true
			files = append(files, fileRec{Path: rel, Role: a.Role})
			return nil
		})
		if werr != nil {
			return werr
		}
	}
	if len(files) == 0 {
		return errors.New("session has no files")
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	entry.Files = files

	meta, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	if err := writeTarFile(tw, entryName, int64(len(meta)), func(fw io.Writer) error {
		_, e := fw.Write(meta)
		return e
	}); err != nil {
		return err
	}
	for _, f := range files {
		p := filepath.Join(home, f.Path)
		fi, err := os.Lstat(p)
		if err != nil {
			return err
		}
		if !fi.Mode().IsRegular() {
			return fmt.Errorf("not a regular file: %s", p)
		}
		src, err := os.Open(p)
		if err != nil {
			return err
		}
		err = writeTarFile(tw, f.Path, fi.Size(), func(fw io.Writer) error {
			_, cerr := io.Copy(fw, src)
			return cerr
		})
		src.Close()
		if err != nil {
			return err
		}
	}
	return tw.Close()
}

func writeTarFile(tw *tar.Writer, name string, size int64, fn func(io.Writer) error) error {
	if err := tw.WriteHeader(&tar.Header{
		Name: name, Mode: 0o600, Size: size,
		Typeflag: tar.TypeReg, ModTime: time.Now(),
	}); err != nil {
		return err
	}
	return fn(tw)
}

// allowedRel 判断 home 相对路径是否落在允许前缀内且无越级。
func allowedRel(rel string) bool {
	if filepath.IsAbs(rel) || strings.HasPrefix(rel, "..") {
		return false
	}
	rel = filepath.ToSlash(rel)
	for _, p := range AllowedPrefixes {
		if strings.HasPrefix(rel, p) {
			return true
		}
	}
	return false
}

// entryMeta 是包内 entry.json 的结构。
type entryMeta struct {
	SchemaVersion int       `json:"schemaVersion"`
	ID            string    `json:"id"`
	Agent         string    `json:"agent"`
	Project       string    `json:"project"`
	MessageCount  int       `json:"messageCount"`
	LastUsed      time.Time `json:"lastUsed"`
	Files         []struct {
		Path string `json:"path"`
		Role string `json:"role"`
	} `json:"files"`
}

// packTempFile 把会话打包为明文 tar.gz 临时文件，返回其 SHA-256。
// 调用方负责关闭并删除临时文件。
func packTempFile(home string, s sessions.Info) (*os.File, string, error) {
	tmp, err := os.CreateTemp("", "cachepal-pack-*.tgz")
	if err != nil {
		return nil, "", err
	}
	hash := sha256.New()
	gz := gzip.NewWriter(io.MultiWriter(tmp, hash))
	if err := packSession(home, s, gz); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return nil, "", err
	}
	if err := gz.Close(); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return nil, "", err
	}
	return tmp, hex.EncodeToString(hash.Sum(nil)), nil
}

// decryptTempFile 把加密包解密为明文临时文件，边写边校验 checksum。
// 调用方负责关闭并删除临时文件。
func decryptTempFile(packFile io.Reader, passphrase, checksum string) (*os.File, error) {
	tmp, err := os.CreateTemp("", "cachepal-open-*.tgz")
	if err != nil {
		return nil, err
	}
	hash := sha256.New()
	if err := Decrypt(io.MultiWriter(tmp, hash), packFile, passphrase); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return nil, err
	}
	if checksum != "" && hex.EncodeToString(hash.Sum(nil)) != checksum {
		tmp.Close()
		os.Remove(tmp.Name())
		return nil, errors.New("checksum mismatch: pack corrupted")
	}
	return tmp, nil
}

// restoreSession 从明文包临时文件把会话写回 home 下原路径。
// missingOnly 时包内任一文件已存在本机则整包跳过（首期不做覆盖，
// 绝不碰运行中的会话）。返回 restored=false 表示因已存在而跳过。
func restoreSession(home string, plain *os.File, missingOnly bool) (bool, error) {
	if _, err := plain.Seek(0, io.SeekStart); err != nil {
		return false, err
	}
	gz, err := gzip.NewReader(plain)
	if err != nil {
		return false, fmt.Errorf("decompress: %w", err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)

	meta, err := readEntry(tr)
	if err != nil {
		return false, err
	}
	if meta.SchemaVersion != 1 {
		return false, fmt.Errorf("unsupported pack schema %d", meta.SchemaVersion)
	}
	if missingOnly {
		for _, f := range meta.Files {
			if _, err := os.Lstat(filepath.Join(home, f.Path)); err == nil {
				return false, nil
			}
		}
	}
	// 逐个写回。包内出现 entry.Files 之外的成员一律拒绝（防伪造多写文件）。
	wanted := map[string]bool{}
	for _, f := range meta.Files {
		wanted[f.Path] = true
	}
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return false, err
		}
		if hdr.Name == entryName {
			continue
		}
		if !wanted[hdr.Name] || !allowedRel(hdr.Name) {
			return false, fmt.Errorf("pack contains unexpected member: %s", hdr.Name)
		}
		dst := filepath.Join(home, hdr.Name)
		if err := writeFileAtomic(dst, 0o600, func(tmp string) error {
			f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
			if err != nil {
				return err
			}
			_, cerr := io.Copy(f, tr)
			if cerr != nil {
				f.Close()
				return cerr
			}
			return f.Close()
		}); err != nil {
			return false, err
		}
	}
	return true, nil
}

func readEntry(tr *tar.Reader) (*entryMeta, error) {
	hdr, err := tr.Next()
	if err == io.EOF {
		return nil, errors.New("pack has no entry.json")
	}
	if err != nil {
		return nil, err
	}
	if hdr.Name != entryName {
		// entry.json 必须是第一个成员（打包顺序保证）。
		return nil, fmt.Errorf("unexpected first member: %s", hdr.Name)
	}
	var m entryMeta
	if err := json.NewDecoder(io.LimitReader(tr, 1<<20)).Decode(&m); err != nil {
		return nil, fmt.Errorf("entry.json: %w", err)
	}
	return &m, nil
}

// Push 把本机会话增量推送到 target。判定规则：
//   - 运行中（ActiveWindow 内有写入）跳过；
//   - 索引里 LastUsed 不早于本地且大小相同 → 未变，跳过；
//   - 本地 LastUsed 晚于远端 PackagedAt → 本地新，覆盖推送，旧包留档；
//   - 其余 → 远端新，跳过。
//
// 推送永不删除索引或他人会话；冲突旧包改名留档。
func Push(target, passphrase, home string, now time.Time) (*PushResult, error) {
	res := &PushResult{Pushed: []string{}, Skipped: []string{}, Conflicts: []string{}, Errors: []string{}}
	local := sessions.Discover(home)
	m, err := loadManifest(target)
	if err != nil {
		return nil, err
	}
	changed := false
	for _, s := range local {
		label := s.Agent + "/" + s.ID
		if now.Sub(s.LastUsed) < ActiveWindow {
			res.Skipped = append(res.Skipped, label+" (active)")
			continue
		}
		ex := m.find(s.ID)
		if ex != nil {
			lu, perr := time.Parse(time.RFC3339, ex.LastUsed)
			if perr == nil {
				// RFC3339 只到秒，两侧统一按秒截断再比，避免亚秒抖动。
				luSec, localSec := lu.Truncate(time.Second), s.LastUsed.Truncate(time.Second)
				if !luSec.Before(localSec) && ex.SizeBytes == s.TotalBytes {
					res.Skipped = append(res.Skipped, label+" (unchanged)")
					continue
				}
				if !localSec.After(luSec) {
					res.Skipped = append(res.Skipped, label+" (remote newer)")
					continue
				}
			}
			old := filepath.Join(storeDir(target), filepath.FromSlash(ex.File))
			if _, err := os.Lstat(old); err == nil {
				stamp := now.UTC().Format("20060102T150405")
				_ = os.Rename(old, strings.TrimSuffix(old, PackExt)+".conflict-"+stamp+PackExt)
				res.Conflicts = append(res.Conflicts, label)
			}
		}
		// 打包为明文临时文件 → 加密写入目标位置。
		plain, checksum, err := packTempFile(home, s)
		if err != nil {
			res.Errors = append(res.Errors, label+": "+err.Error())
			continue
		}
		file := s.Agent + "/" + s.ID + PackExt
		dst := filepath.Join(storeDir(target), filepath.FromSlash(file))
		err = writeFileAtomic(dst, 0o600, func(tmp string) error {
			out, oerr := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
			if oerr != nil {
				return oerr
			}
			if _, serr := plain.Seek(0, io.SeekStart); serr != nil {
				out.Close()
				return serr
			}
			eerr := Encrypt(out, plain, passphrase)
			if cerr := out.Close(); eerr == nil {
				eerr = cerr
			}
			return eerr
		})
		plain.Close()
		os.Remove(plain.Name())
		if err != nil {
			res.Errors = append(res.Errors, label+": "+err.Error())
			continue
		}
		remote := RemoteSession{
			ID: s.ID, Agent: s.Agent, Project: s.Project,
			MessageCount: s.MessageCount, SizeBytes: s.TotalBytes,
			LastUsed:   s.LastUsed.Format(time.RFC3339),
			PackagedAt: now.UTC().Format(time.RFC3339),
			Device:     hostname(), File: file, Checksum: checksum,
		}
		if ex != nil {
			*ex = remote
		} else {
			m.Sessions = append(m.Sessions, remote)
		}
		changed = true
		res.Pushed = append(res.Pushed, label)
	}
	if changed {
		if err := saveManifest(target, m); err != nil {
			res.Errors = append(res.Errors, "manifest: "+err.Error())
		}
	}
	return res, nil
}

// Pull 把 target 上本机没有的会话拉回 home（missingOnly：绝不覆盖本地文件）。
func Pull(target, passphrase, home string) (*PullResult, error) {
	res := &PullResult{Restored: []string{}, Skipped: []string{}, Errors: []string{}}
	m, err := loadManifest(target)
	if err != nil {
		return nil, err
	}
	local := map[string]bool{}
	for _, s := range sessions.Discover(home) {
		local[s.ID] = true
	}
	for _, rs := range m.Sessions {
		label := rs.Agent + "/" + rs.ID
		if local[rs.ID] {
			res.Skipped = append(res.Skipped, label+" (exists)")
			continue
		}
		p, err := safePackPath(storeDir(target), rs.File)
		if err != nil {
			res.Errors = append(res.Errors, label+": "+err.Error())
			continue
		}
		f, err := os.Open(p)
		if err != nil {
			res.Errors = append(res.Errors, label+": pack missing: "+err.Error())
			continue
		}
		plain, derr := decryptTempFile(f, passphrase, rs.Checksum)
		f.Close()
		if derr != nil {
			res.Errors = append(res.Errors, label+": "+derr.Error())
			continue
		}
		restored, rerr := restoreSession(home, plain, true)
		plain.Close()
		os.Remove(plain.Name())
		if rerr != nil {
			res.Errors = append(res.Errors, label+": "+rerr.Error())
			continue
		}
		if !restored {
			res.Skipped = append(res.Skipped, label+" (files exist)")
			continue
		}
		res.Restored = append(res.Restored, label)
	}
	return res, nil
}

// safePackPath 限制索引里的 File 只能落在 Store 目录内。
func safePackPath(root, rel string) (string, error) {
	rel = filepath.ToSlash(rel)
	if strings.Contains(rel, "..") || filepath.IsAbs(rel) {
		return "", errors.New("bad pack path")
	}
	p := filepath.Join(root, rel)
	if !strings.HasPrefix(p, root+string(os.PathSeparator)) {
		return "", errors.New("pack path escapes store")
	}
	return p, nil
}

func hostname() string {
	h, err := os.Hostname()
	if err != nil {
		return "unknown"
	}
	return h
}

// RemoteSummary 供状态页展示远端概况。
type RemoteSummary struct {
	Count      int            `json:"count"`
	Bytes      int64          `json:"bytes"`
	PerAgent   map[string]int `json:"perAgent"`
	UpdatedAt  string         `json:"updatedAt"`
	HasStore   bool           `json:"hasStore"`
	StoreError string         `json:"storeError,omitempty"`
}

// ReadRemoteSummary 只读共享索引，供状态页展示。
func ReadRemoteSummary(target string) RemoteSummary {
	out := RemoteSummary{PerAgent: map[string]int{}}
	m, err := loadManifest(target)
	if err != nil {
		out.StoreError = err.Error()
		return out
	}
	out.HasStore = true
	out.UpdatedAt = m.UpdatedAt
	for _, rs := range m.Sessions {
		out.Count++
		out.Bytes += rs.SizeBytes
		out.PerAgent[rs.Agent]++
	}
	return out
}

// LocalSummary 供状态页展示本机概况。
type LocalSummary struct {
	Count    int            `json:"count"`
	Bytes    int64          `json:"bytes"`
	PerAgent map[string]int `json:"perAgent"`
}

// ReadLocalSummary 只读本机会话概况。
func ReadLocalSummary(home string) LocalSummary {
	out := LocalSummary{PerAgent: map[string]int{}}
	for _, s := range sessions.Discover(home) {
		out.Count++
		out.Bytes += s.TotalBytes
		out.PerAgent[s.Agent]++
	}
	return out
}
