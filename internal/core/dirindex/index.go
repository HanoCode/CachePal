// Package dirindex 维护「目录变更标记」，让二次扫描跳过未变化目录的深度遍历。
//
// 模型是一张单表（逻辑上等价于 SQLite 表 dir_index）：
//
//	dir_path TEXT PRIMARY KEY, last_scan_ts INTEGER, last_change_ts INTEGER,
//	dirty_flag INTEGER, cached_bytes INTEGER, cached_count INTEGER,
//	root_mtime INTEGER
//
// cached_bytes / cached_count / root_mtime 是跳过遍历时必须复用的测量结果与
// 元数据检查基准，缺了它们「跳过」就无从谈起。
//
// 文件系统事件（Watcher）只负责置脏；Index 只回答「这个目录能否复用上次结果」。
// 任何不确定（监听不可用、事件溢出、进程重启且平台不支持历史回放、缓存过旧、
// 根目录 mtime 变化）一律判为脏，退回全量遍历。也就是说：缓存只会让扫描变快，
// 不会让结果变错；删除侧的 TOCTOU 身份复检不依赖本包。
package dirindex

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// SchemaVersion 是持久化格式版本；不匹配时整表丢弃（等价于全量扫描）。
const SchemaVersion = 1

// MaxCacheAge 是缓存结果的最长复用期：即使没有任何事件，也每 24h 深扫一次，
// 兜住监听漏报（如网络卷、权限变化导致的事件缺失）。
const MaxCacheAge = 24 * time.Hour

// Record 是表中的一行。
type Record struct {
	DirPath      string `json:"dir_path"`
	LastScanTS   int64  `json:"last_scan_ts"`
	LastChangeTS int64  `json:"last_change_ts"`
	Dirty        bool   `json:"dirty_flag"`
	CachedBytes  int64  `json:"cached_bytes"`
	CachedCount  int    `json:"cached_count"`
	RootMTime    int64  `json:"root_mtime"`
}

// Store 是持久化后端。默认实现为单 JSON 文件（不引入 SQLite 依赖）；
// 将来换 SQLite 只需实现同一接口，表结构见包注释。
type Store interface {
	Load() (map[string]Record, error)
	Save(map[string]Record) error
}

// pathNode 按路径段索引祖先与后代，事件不再遍历无关记录。
type pathNode struct {
	path     string
	children map[string]*pathNode
}

func pathParts(path string) []string {
	return strings.Split(strings.TrimSuffix(filepath.Clean(path), string(filepath.Separator)), string(filepath.Separator))
}

func (n *pathNode) add(path string) {
	for _, part := range pathParts(path) {
		if n.children == nil {
			n.children = map[string]*pathNode{}
		}
		if n.children[part] == nil {
			n.children[part] = &pathNode{}
		}
		n = n.children[part]
	}
	n.path = path
}

// Index 是线程安全的目录标记表。
type Index struct {
	mu      sync.Mutex
	rows    map[string]Record
	store   Store
	now     func() time.Time
	enabled bool
	paths   *pathNode
}

// Open 加载索引。加载失败返回空表（首次扫描即全量），不返回错误。
func Open(store Store) *Index {
	idx := &Index{rows: map[string]Record{}, store: store, now: time.Now, enabled: true, paths: &pathNode{}}
	if store != nil {
		if rows, err := store.Load(); err == nil && rows != nil {
			idx.rows = rows
		}
	}
	for path := range idx.rows {
		idx.paths.add(path)
	}
	return idx
}

// Disable 让 Lookup 永远返回未命中（监听不可用时由调用方选择是否禁用；
// 默认不禁用，靠 InvalidateAll + MaxCacheAge 保证正确）。
func (i *Index) Disable() {
	i.mu.Lock()
	i.enabled = false
	i.mu.Unlock()
}

// Lookup 判断 dir 能否复用缓存。命中条件全部满足才返回 ok=true：
// 已记录、未置脏、未超 MaxCacheAge、根目录 mtime 与记录一致（元数据检查）。
func (i *Index) Lookup(dir string) (bytes int64, count int, ok bool) {
	dir = filepath.Clean(dir)
	i.mu.Lock()
	r, found := i.rows[dir]
	enabled := i.enabled
	i.mu.Unlock()
	if !enabled || !found || r.Dirty {
		return 0, 0, false
	}
	if i.now().Sub(time.Unix(0, r.LastScanTS)) > MaxCacheAge {
		return 0, 0, false
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.ModTime().UnixNano() != r.RootMTime {
		return 0, 0, false
	}
	return r.CachedBytes, r.CachedCount, true
}

// Put 记录一次深度遍历的结果并清除脏标记。
// scanStarted 是遍历开始时刻：若遍历期间收到事件（LastChangeTS >= scanStarted，时钟分辨率内视为期间），
// 保持脏标记，下次仍深扫。
func (i *Index) Put(dir string, bytes int64, count int, scanStarted time.Time) {
	dir = filepath.Clean(dir)
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	r, existed := i.rows[dir]
	if !existed {
		i.paths.add(dir)
	}
	r.DirPath = dir
	r.LastScanTS = i.now().UnixNano()
	r.CachedBytes, r.CachedCount = bytes, count
	r.RootMTime = info.ModTime().UnixNano()
	r.Dirty = r.LastChangeTS >= scanStarted.UnixNano()
	i.rows[dir] = r
}

// MarkChanged 把事件路径所在的全部已记录祖先目录置脏。
// 事件路径可能是文件或子目录；被跟踪的是规则根目录，因此按前缀向上匹配。
func (i *Index) MarkChanged(path string) {
	path = filepath.Clean(path)
	ts := i.now().UnixNano()
	i.mu.Lock()
	defer i.mu.Unlock()
	mark := func(dir string) {
		r := i.rows[dir]
		r.Dirty, r.LastChangeTS = true, ts
		i.rows[dir] = r
	}
	node := i.paths
	for _, part := range pathParts(path) {
		if node == nil {
			return
		}
		if node.path != "" {
			mark(node.path)
		}
		node = node.children[part]
	}
	var visit func(*pathNode)
	visit = func(n *pathNode) {
		if n == nil {
			return
		}
		if n.path != "" {
			mark(n.path)
		}
		for _, child := range n.children {
			visit(child)
		}
	}
	visit(node)
}

// InvalidateAll 把全部记录置脏。用于：监听启动失败、事件溢出、
// 进程重启后平台不支持历史回放。
func (i *Index) InvalidateAll() {
	ts := i.now().UnixNano()
	i.mu.Lock()
	defer i.mu.Unlock()
	for dir, r := range i.rows {
		r.Dirty, r.LastChangeTS = true, ts
		i.rows[dir] = r
	}
}

// Dirs 返回全部已跟踪目录，供 Watcher 订阅。
func (i *Index) Dirs() []string {
	i.mu.Lock()
	defer i.mu.Unlock()
	out := make([]string, 0, len(i.rows))
	for d := range i.rows {
		out = append(out, d)
	}
	return out
}

// Flush 持久化。失败只影响下次启动的命中率。
func (i *Index) Flush() error {
	if i.store == nil {
		return nil
	}
	i.mu.Lock()
	snapshot := make(map[string]Record, len(i.rows))
	for k, v := range i.rows {
		snapshot[k] = v
	}
	i.mu.Unlock()
	return i.store.Save(snapshot)
}

// FileStore 是默认 Store：单个 JSON 文件，原子写。
type FileStore struct{ Path string }

type fileFormat struct {
	Version int      `json:"version"`
	Rows    []Record `json:"rows"`
}

func (f FileStore) Load() (map[string]Record, error) {
	raw, err := os.ReadFile(f.Path)
	if err != nil {
		return nil, err
	}
	var ff fileFormat
	if err := json.Unmarshal(raw, &ff); err != nil || ff.Version != SchemaVersion {
		return nil, err
	}
	out := make(map[string]Record, len(ff.Rows))
	for _, r := range ff.Rows {
		out[r.DirPath] = r
	}
	return out, nil
}

func (f FileStore) Save(rows map[string]Record) error {
	ff := fileFormat{Version: SchemaVersion}
	for _, r := range rows {
		ff.Rows = append(ff.Rows, r)
	}
	raw, err := json.Marshal(ff)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(f.Path), 0o700); err != nil {
		return err
	}
	tmp := f.Path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, f.Path)
}
