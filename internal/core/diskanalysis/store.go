package diskanalysis

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// SnapshotsPerRoot 是每个根路径保留的快照份数上限；保存第 N+1 份时按
// 时间淘汰最旧的。
const SnapshotsPerRoot = 10

// SnapshotMeta 是快照列表项（不含目录明细，供前端选择对比对象）。
type SnapshotMeta struct {
	ID              string    `json:"id"`
	Root            string    `json:"root"`
	ScannedAt       time.Time `json:"scannedAt"`
	TotalBytes      int64     `json:"totalBytes"`
	TotalEntryCount int64     `json:"totalEntryCount"`
	Truncated       bool      `json:"truncated"`
}

// SnapStore 是快照的文件持久化后端：单 JSON 文件原子写，按根路径分目录。
type SnapStore struct {
	mu sync.Mutex
	// Dir 是存储根目录（通常 ~/.cachepal/diskanalysis/snapshots）。
	Dir string
	// Now 用于测试注入；nil 时用 time.Now。
	Now func() time.Time
}

func (s *SnapStore) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Save 原子写入快照并修剪该根路径的超额旧快照。
func (s *SnapStore) Save(snap *Snapshot) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if snap == nil || snap.Root == "" || snap.ID == "" {
		return fmt.Errorf("快照缺少 root 或 id")
	}
	if snap.SchemaVersion != SchemaVersion {
		return fmt.Errorf("快照版本不匹配: %d", snap.SchemaVersion)
	}
	dir := filepath.Join(s.Dir, rootSlug(snap.Root))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	file := filepath.Join(dir, snapshotFile(snap))
	tmp := file + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	buffer := bufio.NewWriterSize(f, 64<<10)
	encodeErr := writeSnapshot(buffer, snap)
	if encodeErr == nil {
		encodeErr = buffer.Flush()
	}
	closeErr := f.Close()
	if encodeErr != nil {
		return encodeErr
	}
	if closeErr != nil {
		return closeErr
	}
	if err := os.Rename(tmp, file); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := s.saveMeta(file, snapshotMeta(snap)); err != nil {
		return err
	}
	s.prune(snap.Root)
	return nil
}

// List 返回某根路径的快照元数据列表，新→旧。
func (s *SnapStore) List(root string) []SnapshotMeta {
	dir := filepath.Join(s.Dir, rootSlug(root))
	ents, err := os.ReadDir(dir)
	if err != nil {
		return []SnapshotMeta{}
	}
	metas := make([]SnapshotMeta, 0, len(ents))
	for _, ent := range ents {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".json") || strings.HasSuffix(ent.Name(), ".tmp") {
			continue
		}
		meta, err := s.loadMeta(filepath.Join(dir, ent.Name()))
		if err != nil || meta.Root != root {
			continue
		}
		metas = append(metas, meta)
	}
	sort.Slice(metas, func(i, j int) bool { return metas[i].ScannedAt.After(metas[j].ScannedAt) })
	return metas
}

// Load 读取一份快照；缺失、id 非法或版本不匹配返回 false。
func (s *SnapStore) Load(root, id string) (*Snapshot, bool) {
	if root == "" || id == "" || strings.ContainsAny(id, "/\\.") {
		return nil, false
	}
	snap, err := s.loadFile(filepath.Join(s.Dir, rootSlug(root), id+".json"))
	if err != nil || snap.SchemaVersion != SchemaVersion || snap.Root != root || snap.ID != id {
		return nil, false
	}
	return snap, true
}

// Roots 返回有快照的根路径列表（无序，去重）。目录 slug 是单向映射，
// 这里从每个 slug 目录内的任意一份快照内容反推真实根路径。
func (s *SnapStore) Roots() []string {
	ents, err := os.ReadDir(s.Dir)
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	roots := []string{}
	for _, ent := range ents {
		if !ent.IsDir() {
			continue
		}
		files, err := os.ReadDir(filepath.Join(s.Dir, ent.Name()))
		if err != nil {
			continue
		}
		for _, f := range files {
			if f.IsDir() || !strings.HasSuffix(f.Name(), ".json") || strings.HasSuffix(f.Name(), ".tmp") {
				continue
			}
			snap, err := s.loadMeta(filepath.Join(s.Dir, ent.Name(), f.Name()))
			if err != nil || snap.Root == "" || seen[snap.Root] {
				continue
			}
			seen[snap.Root] = true
			roots = append(roots, snap.Root)
			break
		}
	}
	return roots
}

// prune 淘汰该根路径下超出 SnapshotsPerRoot 的最旧快照。
func (s *SnapStore) prune(root string) {
	metas := s.List(root)
	if len(metas) <= SnapshotsPerRoot {
		return
	}
	dir := filepath.Join(s.Dir, rootSlug(root))
	for _, m := range metas[SnapshotsPerRoot:] {
		_ = os.Remove(filepath.Join(dir, m.ID+".json"))
		_ = os.Remove(filepath.Join(dir, m.ID+".json.meta"))
	}
}

// writeSnapshot 分批编码目录记录，避免为几十万条记录构造整份 JSON 缓冲。
func writeSnapshot(w io.Writer, snap *Snapshot) error {
	header := struct {
		SchemaVersion int `json:"schemaVersion"`
		SnapshotMeta
	}{snap.SchemaVersion, snapshotMeta(snap)}
	raw, err := json.Marshal(header)
	if err != nil {
		return err
	}
	if _, err = w.Write(raw[:len(raw)-1]); err != nil {
		return err
	}
	if _, err = io.WriteString(w, ",\"dirs\":["); err != nil {
		return err
	}
	encoder := json.NewEncoder(w)
	for i := range snap.Dirs {
		if i > 0 {
			if _, err = io.WriteString(w, ","); err != nil {
				return err
			}
		}
		if err = encoder.Encode(snap.Dirs[i]); err != nil {
			return err
		}
	}
	_, err = io.WriteString(w, "]}")
	return err
}

func snapshotMeta(snap *Snapshot) SnapshotMeta {
	return SnapshotMeta{ID: snap.ID, Root: snap.Root, ScannedAt: snap.ScannedAt, TotalBytes: snap.TotalBytes, TotalEntryCount: snap.TotalEntryCount, Truncated: snap.Truncated}
}

// loadMeta 新快照只读取轻量旁车索引；旧格式首次读取后补建索引。
func (s *SnapStore) loadMeta(path string) (SnapshotMeta, error) {
	var meta SnapshotMeta
	if raw, err := os.ReadFile(path + ".meta"); err == nil && json.Unmarshal(raw, &meta) == nil && meta.ID != "" {
		return meta, nil
	}
	snap, err := s.loadFile(path)
	if err != nil {
		return meta, err
	}
	meta = snapshotMeta(snap)
	_ = s.saveMeta(path, meta)
	return meta, nil
}

func (s *SnapStore) saveMeta(path string, meta SnapshotMeta) error {
	raw, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".meta-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, writeErr := f.Write(raw)
	closeErr := f.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path+".meta")
}

func (s *SnapStore) loadFile(path string) (*Snapshot, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var snap Snapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return nil, err
	}
	return &snap, nil
}

// snapshotFile 以 ID 命名（服务层保证同根路径内唯一），时间取自内容。
func snapshotFile(snap *Snapshot) string {
	return snap.ID + ".json"
}

// rootSlug 把根路径映射为安全的单级目录名：可读前缀 + 路径指纹，
// 避免特殊字符与大小写不敏感文件系统上的冲突。
func rootSlug(root string) string {
	var b strings.Builder
	for _, r := range root {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '.' {
			b.WriteRune(r)
			continue
		}
		b.WriteByte('_')
	}
	name := b.String()
	if len(name) > 64 {
		name = name[:64]
	}
	sum := sha256.Sum256([]byte(root))
	return fmt.Sprintf("%s-%s", name, hex.EncodeToString(sum[:4]))
}
