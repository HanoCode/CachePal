// Package duplicates 的全量哈希结果缓存。
//
// 只缓存与扫描时身份（size + mtime）匹配的全量 sha256；删除前的
// identity 复检仍照常执行，因此缓存不会让旧内容冒充新内容。
package duplicates

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// HashCacheVersion 是缓存结构版本；变更时整表丢弃。
const HashCacheVersion = 1

// MaxHashCacheEntries 限制持久化规模，避免超大目录把缓存文件撑爆。
const MaxHashCacheEntries = 100000

// hashEntry 是一条缓存记录。
type hashEntry struct {
	Size    int64     `json:"size"`
	ModTime time.Time `json:"mtime"`
	Hash    string    `json:"hash"`
}

type cacheFormat struct {
	Version int                  `json:"version"`
	Rows    map[string]hashEntry `json:"rows"`
}

type fileHashCache struct {
	mu    sync.Mutex
	path  string
	rows  map[string]hashEntry
	dirty bool
}

// DefaultHashCachePath 返回缓存文件路径；取不到用户目录时返回空串。
func DefaultHashCachePath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".cachepal", "duplicates", "hash-cache.json")
}

// DefaultHashCache 打开默认缓存；无用户目录时返回 nil（禁用缓存）。
func DefaultHashCache() *fileHashCache {
	path := DefaultHashCachePath()
	if path == "" {
		return nil
	}
	return openFileHashCache(path)
}

func openFileHashCache(path string) *fileHashCache {
	c := &fileHashCache{path: path, rows: map[string]hashEntry{}}
	if raw, err := os.ReadFile(path); err == nil {
		var ff cacheFormat
		if json.Unmarshal(raw, &ff) == nil && ff.Version == HashCacheVersion && ff.Rows != nil {
			c.rows = ff.Rows
		}
	}
	return c
}

// Lookup 返回缓存的哈希；大小或修改时间不一致即未命中。
func (c *fileHashCache) Lookup(path string, size int64, modTime time.Time) (string, bool) {
	if c == nil {
		return "", false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.rows[path]
	if !ok || e.Size != size || !e.ModTime.Equal(modTime) || e.Hash == "" {
		return "", false
	}
	return e.Hash, true
}

// Put 写入一条缓存。超过上限时简单淘汰约一半记录，保持文件有界。
func (c *fileHashCache) Put(path string, size int64, modTime time.Time, hash string) {
	if c == nil || hash == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.rows) >= MaxHashCacheEntries {
		keys := make([]string, 0, len(c.rows))
		for k := range c.rows {
			keys = append(keys, k)
		}
		for _, k := range keys[:len(keys)/2] {
			delete(c.rows, k)
		}
	}
	c.rows[path] = hashEntry{Size: size, ModTime: modTime, Hash: hash}
	c.dirty = true
}

// systemLoadHigh 报告系统负载是否较高（简化实现）
func (c *fileHashCache) systemLoadHigh() bool {
	// 在实际实现中，这里应该检查系统负载
	// 为了简化，我们返回false
	return false
}

// Flush 原子写缓存。失败只影响下次命中率，不影响扫描结果。
func (c *fileHashCache) Flush() error {
	if c == nil || !c.dirty {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	ff := cacheFormat{Version: HashCacheVersion, Rows: c.rows}
	raw, err := json.Marshal(ff)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(c.path), 0o700); err != nil {
		return err
	}
	tmp := c.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, c.path); err != nil {
		return err
	}
	c.dirty = false
	return nil
}
