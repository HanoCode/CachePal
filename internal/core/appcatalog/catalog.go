package appcatalog

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// 内置库的加载与在线更新。
//
// 体积策略：内置库以 gzip 压缩的 JSON 嵌入二进制（见 catalogdata.go），
// 解压后常驻内存。实测 cask 可操作子集 + winget 全量压缩后约 800 KB，
// 因此默认全局可用，不需要用户先在设置里下载。在线更新（SetRemotePack）
// 只在用户主动点击时拉取，用于跟上上游数据变化，而非首次可用。

// PackMeta 是一次加载的元信息，供设置页展示。
type PackMeta struct {
	// Source 为 builtin 或 remote。
	Source string `json:"source"`
	// Version 是目录格式版本。
	Version int `json:"version"`
	// BuiltAt 是生成时间（内置库取生成器写入的时间）。
	BuiltAt string `json:"builtAt"`
	// Casks / Winget 是记录数。
	Casks  int `json:"casks"`
	Winget int `json:"winget"`
	// ZapPaths 是内置库里可用的残留路径总数。
	ZapPaths int `json:"zapPaths"`
	// SHA256 仅在 remote 时有值。
	SHA256 string `json:"sha256,omitempty"`
	// FetchedAt 是远程包的下载时间，仅 remote 时有值。
	FetchedAt string `json:"fetchedAt,omitempty"`
}

// PackStatus 是当前生效的数据状态。
type PackStatus struct {
	Active PackMeta  `json:"active"`
	Remote *PackMeta `json:"remote,omitempty"`
}

var (
	statusMu sync.RWMutex
	status   PackStatus
	// builtinOnce 保证内置库只解析一次；builtinCat / builtinErr 保存结果，
	// 供多次调用拿到同样的返回值（sync.Once 内嵌的错误不会自动缓存）。
	builtinOnce sync.Once
	builtinCat  *Catalog
	builtinErr  error
	builtinMeta PackMeta
)

// BuiltinCatalog 解析内置库（幂等，结果跨调用缓存）。
// BuiltinCatalog 解析内置库（幂等，结果跨调用缓存）。
//
// 解析结果只做一次（sync.Once），但每次都确保索引已装载：测试里可能用
// SetCatalog(nil) 清空过索引，此时这里会把缓存的内置数据重新装回去，
// 避免出现「数据在、索引为空」的中间态。
func BuiltinCatalog() (*Catalog, error) {
	builtinOnce.Do(func() {
		builtinCat, builtinErr = decodeCatalog(builtinCatalogGz)
		if builtinErr != nil {
			return
		}
		builtinMeta = metaOf(builtinCat, "builtin", "")
	})
	if builtinErr != nil || builtinCat == nil {
		return builtinCat, builtinErr
	}
	// 索引为空、或当前索引不是内置/远程数据（例如被测试塞入了别的目录）时重新装载，
	// 避免覆盖用户已下载的远程数据。
	switch currentSource() {
	case "builtin":
		// 已装载；同步状态（init 第一次进来时 Active 可能尚未设置）。
		if Status().Active.Source != "builtin" {
			setActive(builtinMeta)
		}
	case "remote":
		// 用户已下载远程数据，保持不动。
	default:
		SetCatalogSource(builtinCat, "builtin")
		setActive(builtinMeta)
	}
	return builtinCat, builtinErr
}

// decodeCatalog 解压并校验一个目录文件。
func decodeCatalog(raw []byte) (*Catalog, error) {
	if len(raw) == 0 {
		return nil, errors.New("软件信息库为空")
	}
	zr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("软件信息库解压失败: %w", err)
	}
	defer zr.Close()
	// 限制解压后大小，防压缩炸弹（实测数据远小于此上限）。
	body, err := io.ReadAll(io.LimitReader(zr, 64<<20))
	if err != nil {
		return nil, fmt.Errorf("软件信息库解压失败: %w", err)
	}
	var cat Catalog
	if err := json.Unmarshal(body, &cat); err != nil {
		return nil, fmt.Errorf("软件信息库格式错误: %w", err)
	}
	if cat.Version != SchemaVersion {
		return nil, fmt.Errorf("软件信息库版本 %d 与程序支持的 %d 不符", cat.Version, SchemaVersion)
	}
	cleanCatalog(&cat)
	return &cat, nil
}

func metaOf(c *Catalog, source, sum string) PackMeta {
	m := PackMeta{Source: source, Version: c.Version, BuiltAt: c.BuiltAt, Casks: len(c.Casks), Winget: len(c.Winget), SHA256: sum}
	for i := range c.Casks {
		m.ZapPaths += len(c.Casks[i].Zap)
	}
	return m
}

func setActive(m PackMeta) {
	statusMu.Lock()
	status.Active = m
	statusMu.Unlock()
}

// Status 返回当前生效的数据状态。
func Status() PackStatus {
	statusMu.RLock()
	defer statusMu.RUnlock()
	return status
}

// SetRemotePack 用一份已经过 SHA-256 校验的远程数据包替换当前索引。
//
// 远程包与内置库格式相同（gzip 的 Catalog JSON）。校验失败、版本不符或
// 解析失败一律拒绝并保留原数据，返回的错误应展示给用户。
// expectedSHA256 必须由调用方从带签名的清单里取得，不能来自包本体。
func SetRemotePack(raw []byte, expectedSHA256 string) (PackMeta, error) {
	want := strings.ToLower(strings.TrimSpace(expectedSHA256))
	if len(want) != 64 {
		return PackMeta{}, errors.New("软件信息库缺少有效的 SHA-256 校验值，拒绝安装")
	}
	sum := sha256.Sum256(raw)
	got := hex.EncodeToString(sum[:])
	if got != want {
		return PackMeta{}, fmt.Errorf("软件信息库校验失败：期望 %s，实际 %s", want, got)
	}
	cat, err := decodeCatalog(raw)
	if err != nil {
		return PackMeta{}, err
	}
	SetCatalogSource(cat, "remote")
	meta := metaOf(cat, "remote", want)
	setActive(meta)
	statusMu.Lock()
	status.Remote = &meta
	statusMu.Unlock()
	return meta, nil
}

// LoadRemotePackFile 从磁盘读取并安装一份远程数据包（见 SetRemotePack）。
func LoadRemotePackFile(path, expectedSHA256 string) (PackMeta, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return PackMeta{}, err
	}
	return SetRemotePack(raw, expectedSHA256)
}

// 远程数据的落盘位置与缓存失效。下载逻辑在 services 层，这里只提供
// 解析与安装（纯函数 + 文件读写），便于单测。
var (
	remotePackPathFunc     = defaultRemotePackPath
	remotePackMetaPathFunc = defaultRemotePackMetaPath
)

// RemotePackPath 返回远程数据包的缓存路径（空表示无法确定家目录）。
func RemotePackPath() string { return remotePackPathFunc() }

// SaveRemotePack 下载成功后把数据包与元信息落盘，供下次启动复用。
func SaveRemotePack(raw []byte, meta PackMeta) error {
	p := remotePackPathFunc()
	if p == "" {
		return errors.New("无法确定缓存目录")
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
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
	meta.Source = "remote"
	meta.FetchedAt = time.Now().Format(time.RFC3339)
	if mp := remotePackMetaPathFunc(); mp != "" {
		if b, err := json.Marshal(meta); err == nil {
			_ = os.WriteFile(mp, b, 0o600)
		}
	}
	statusMu.Lock()
	status.Remote = &meta
	statusMu.Unlock()
	return nil
}

// ClearRemotePack 删除已缓存的远程数据包，回退到内置库。
func ClearRemotePack() error {
	if p := remotePackPathFunc(); p != "" {
		_ = os.Remove(p)
	}
	if mp := remotePackMetaPathFunc(); mp != "" {
		_ = os.Remove(mp)
	}
	statusMu.Lock()
	status.Remote = nil
	statusMu.Unlock()
	cat, err := BuiltinCatalog()
	if err != nil {
		return err
	}
	// 恢复为内置库：来源标记必须一起改回 builtin，否则下次 BuiltinCatalog
	// 会误以为当前仍是远程数据而跳过装载。
	SetCatalogSource(cat, "builtin")
	setActive(metaOf(cat, "builtin", ""))
	return nil
}

// init 在程序启动时加载：先内置库，再尝试已缓存的远程数据包。
// 远程包损坏或被篡改时静默回退到内置库（不阻断启动）。
func init() {
	if _, err := BuiltinCatalog(); err != nil {
		return
	}
	p := remotePackPathFunc()
	if p == "" {
		return
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return
	}
	var meta PackMeta
	mp := remotePackMetaPathFunc()
	if mp == "" {
		return
	}
	if b, err := os.ReadFile(mp); err == nil {
		_ = json.Unmarshal(b, &meta)
	}
	if meta.SHA256 == "" {
		// 没有校验值的缓存不可信：删除并回退。
		_ = os.Remove(p)
		return
	}
	if _, err := SetRemotePack(raw, meta.SHA256); err != nil {
		_ = os.Remove(p)
	}
}

// SetStoragePathForTest 把远程数据的落盘目录指向指定目录，返回
// 一个恢复函数（调用它即可回到设置前的行为）。
// 仅供测试使用：避免测试把构造的假数据包写进开发者的真实用户目录。
// dir 为空表示恢复为 $HOME/.cachepal/app-catalog。
func SetStoragePathForTest(dir string) (restore func()) {
	cacheMu.Lock()
	prevPath, prevMeta := remotePackPathFunc, remotePackMetaPathFunc
	if dir == "" {
		remotePackPathFunc, remotePackMetaPathFunc = defaultRemotePackPath, defaultRemotePackMetaPath
	} else {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			cacheMu.Unlock()
			return func() {}
		}
		packPath := filepath.Join(dir, "catalog.json.gz")
		metaPath := filepath.Join(dir, "meta.json")
		remotePackPathFunc = func() string { return packPath }
		remotePackMetaPathFunc = func() string { return metaPath }
	}
	cacheMu.Unlock()
	return func() {
		cacheMu.Lock()
		remotePackPathFunc, remotePackMetaPathFunc = prevPath, prevMeta
		cacheMu.Unlock()
	}
}

// defaultRemotePackPath 返回默认的数据包路径。
func defaultRemotePackPath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".cachepal", "app-catalog", "catalog.json.gz")
}

// defaultRemotePackMetaPath 返回默认的元信息路径。
func defaultRemotePackMetaPath() string {
	p := defaultRemotePackPath()
	if p == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(p), "meta.json")
}
