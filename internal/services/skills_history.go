package services

// 技能版本历史（对齐 cleanzo skill_history 设计）：任何会改写技能目录的
// 操作（升级、恢复替换）之前先把当前内容完整快照进历史；用户可随时列出并
// 恢复到原始路径。快照存放在 CachePal 数据目录的 skill-versions/ 下。

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// SkillVersion 是一条可恢复的版本记录。
type SkillVersion struct {
	ID     string `json:"id"`
	Path   string `json:"path"`
	Name   string `json:"name"`
	Action string `json:"action"` // upgrade, rollback, restore
	At     int64  `json:"at"`     // 毫秒时间戳
	Exists bool   `json:"exists"` // 原始路径当前是否存在（决定恢复交互）
}

type skillVersionState struct {
	SkillVersion
	Hash   string      `json:"hash"`
	Origin SkillOrigin `json:"origin"`
}

const maxSkillVersionMeta = 16 << 20

var skillVersionIDRe = regexp.MustCompile(`^version-[0-9]+$`)

func skillHistoryDir() string {
	return filepath.Join(skillsDataDir(), "skill-versions")
}

// snapshotSkillFolder 把 folder 的内容完整复制到 dst（保留软链与可执行位）。
func snapshotSkillFolder(ctx context.Context, src, dst string) error {
	if err := os.Mkdir(dst, 0o700); err != nil {
		return err
	}
	return copySkillTree(src, dst)
}

// createSkillVersion 在改写 folder 前保存一份快照，返回记录。
func createSkillVersion(ctx context.Context, folder, action string, origin SkillOrigin) (SkillVersion, error) {
	root := skillHistoryDir()
	if err := os.MkdirAll(root, 0o700); err != nil {
		return SkillVersion{}, err
	}
	if info, err := os.Lstat(root); err != nil || !info.IsDir() {
		return SkillVersion{}, errSkillNotEntry
	}
	version, err := os.MkdirTemp(root, "version-")
	if err != nil {
		return SkillVersion{}, err
	}
	contents := filepath.Join(version, "contents")
	if err := snapshotSkillFolder(ctx, folder, contents); err != nil {
		_ = os.RemoveAll(version)
		return SkillVersion{}, err
	}
	// 快照是文件夹的完整拷贝（含 .DS_Store 等），用快照指纹而不是来源哈希，
	// 保证恢复时的完整性校验与快照内容一致。
	digest, err := snapshotFingerprint(contents)
	if err != nil {
		_ = os.RemoveAll(version)
		return SkillVersion{}, err
	}
	state := skillVersionState{
		SkillVersion: SkillVersion{
			ID:     filepath.Base(version),
			Path:   folder,
			Name:   filepath.Base(folder),
			Action: action,
			At:     time.Now().UnixMilli(),
		},
		Origin: origin,
		Hash:   digest,
	}
	data, err := json.Marshal(state)
	if err == nil && len(data) > maxSkillVersionMeta {
		err = errSkillTooLarge
	}
	if err == nil {
		err = os.WriteFile(filepath.Join(version, "meta.json"), data, 0o600)
	}
	if err != nil {
		_ = os.RemoveAll(version)
		return SkillVersion{}, err
	}
	return state.SkillVersion, nil
}

// snapshotFingerprint 对快照内容做指纹：相对路径 + 类型 + 权限 + 内容哈希。
func snapshotFingerprint(dir string) (string, error) {
	files := map[string]string{}
	var total int64
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == dir {
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			link, err := os.Readlink(p)
			if err != nil {
				return err
			}
			files[filepath.ToSlash(rel)] = "link:" + link
		case info.IsDir():
			files[filepath.ToSlash(rel)] = "directory"
		case info.Mode().IsRegular():
			if total > 2<<30 {
				return errSkillTooLarge
			}
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			total += int64(len(data))
			files[filepath.ToSlash(rel)] = fmt.Sprintf("file:%o:%x", info.Mode().Perm(), data)
		default:
			return fmt.Errorf("unsupported skill entry %s", rel)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	h := sha256.New()
	for _, p := range paths {
		fmt.Fprintf(h, "%q\x00%q\x00", p, files[p])
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

// ListSkillHistory 列出保存的版本；folder 非空时只列出该路径的版本。
func (s *SkillsService) ListSkillHistory(folder string) ([]SkillVersion, error) {
	out := []SkillVersion{}
	if folder != "" {
		folder = filepath.Clean(folder)
	}
	root := skillHistoryDir()
	info, err := os.Lstat(root)
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return out, nil
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		state, err := readSkillVersion(entry.Name())
		if err == nil && (folder == "" || sameSkillPath(folder, state.Path)) {
			out = append(out, state.SkillVersion)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].At == out[j].At {
			return out[i].ID > out[j].ID
		}
		return out[i].At > out[j].At
	})
	return out, nil
}

func sameSkillPath(a, b string) bool {
	return withinPath(a, b) && withinPath(b, a)
}

// readSkillVersion 读取一条版本记录并校验其结构完好。
func readSkillVersion(id string) (skillVersionState, error) {
	var state skillVersionState
	if !skillVersionIDRe.MatchString(id) {
		return state, errSkillNotEntry
	}
	root := skillHistoryDir()
	dir := filepath.Join(root, id)
	contents := filepath.Join(dir, "contents")
	for _, p := range []string{root, dir, contents} {
		info, err := os.Lstat(p)
		if err != nil || !info.IsDir() {
			return state, errSkillNotEntry
		}
	}
	meta := filepath.Join(dir, "meta.json")
	info, err := os.Lstat(meta)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxSkillVersionMeta {
		return state, errSkillNotEntry
	}
	data, err := os.ReadFile(meta)
	if err != nil {
		return state, err
	}
	if err := json.Unmarshal(data, &state); err != nil {
		return state, err
	}
	if state.ID != id || !filepath.IsAbs(state.Path) || state.Path != filepath.Clean(state.Path) || state.Name != filepath.Base(state.Path) {
		return state, errSkillNotEntry
	}
	if _, err := os.Lstat(state.Path); err == nil {
		state.Exists = true
	} else if !errors.Is(err, fs.ErrNotExist) {
		return state, err
	}
	return state, nil
}

// RestoreSkillVersion 把保存的版本恢复到原始路径。路径被占用时需要显式
// replace 确认；当前内容会先存入历史再被替换。
func (s *SkillsService) RestoreSkillVersion(id string, replace bool) error {
	if err := s.skillsEnabled(); err != nil {
		return err
	}
	state, err := readSkillVersion(id)
	if err != nil {
		return err
	}
	if err := s.validSkillRestorePath(state.Path); err != nil {
		return err
	}
	contents := filepath.Join(skillHistoryDir(), id, "contents")
	digest, err := snapshotFingerprint(contents)
	if err != nil {
		return err
	}
	if digest != state.Hash {
		return errSkillMismatch
	}
	ctx := context.Background()
	if state.Exists {
		if !replace {
			return errors.New("restore-occupied")
		}
		if err := s.knownSkillFolder(state.Path); err != nil {
			return err
		}
		if _, err := os.Lstat(filepath.Join(state.Path, ".git")); !errors.Is(err, fs.ErrNotExist) {
			return errors.New("git-skill-use-git")
		}
		current := s.skillOriginOf(ctx, state.Path, filepath.Base(state.Path))
		err := swapSkillFolder(state.Path, contents, func() error {
			// 替换前把当前内容存进历史，可再次恢复。
			if _, err := createSkillVersion(ctx, state.Path, "rollback", current); err != nil {
				return fmt.Errorf("save skill version: %w", err)
			}
			return nil
		})
		if err != nil {
			return err
		}
	} else {
		parent := filepath.Dir(state.Path)
		if err := os.MkdirAll(parent, 0o755); err != nil {
			return err
		}
		staging, err := os.MkdirTemp(parent, ".cachepal-skill-restore-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(staging)
		staged := filepath.Join(staging, "contents")
		if err := snapshotSkillFolder(ctx, contents, staged); err != nil {
			return err
		}
		if err := os.Rename(staged, state.Path); err != nil {
			return err
		}
	}
	if err := saveSkillRecord(state.Path, skillRecord{Origin: state.Origin, UpdatedAt: time.Now().Unix()}); err != nil {
		return errors.Join(errors.New("installed-source-not-saved"), err)
	}
	return nil
}

// validSkillRestorePath 限定恢复目标必须在配置的技能根目录之下。
func (s *SkillsService) validSkillRestorePath(folder string) error {
	if !filepath.IsAbs(folder) || strings.HasPrefix(filepath.Base(folder), ".") {
		return errSkillNotEntry
	}
	for _, dir := range s.skillDirsResolved() {
		if withinPath(folder, dir) && filepath.Dir(folder) == dir {
			return nil
		}
	}
	// 历史记录可能指向已调整过的目录；只要是任一技能根的直接子项都允许。
	for _, dir := range s.skillDirsResolved() {
		if withinPath(folder, dir) {
			return nil
		}
	}
	return errSkillNotEntry
}
