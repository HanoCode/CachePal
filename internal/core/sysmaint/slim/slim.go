// Package slim 提供系统瘦身条目的测量与引导（系统维护模块，docs/sysmaint-design.md §3.6）。
//
// 硬约束（docs/sysmaint-design.md §1 约束 4）：**清理与开关类命令一律不执行**——
// powercfg / StartComponentCleanup 只出现在 Guide 字段（官方命令原文，用户复制后
// 自行执行）。唯一的执行调用是 DISM 的 /AnalyzeComponentStore——它是**只读分析**，
// 不修改任何系统状态，用于获取组件存储可回收大小（light-c 同款）。
//
// 四条目（对齐 light-c system_slim；WSL2 虚拟磁盘条目参考 temp/sifty
// optimize.py 的 compact-vhd 操作，文档见其 site/guides/shrink-wsl2-vhdx.html）：
//   - hibernation：hiberfil.sys 存在性与大小 + 注册表 HibernateEnabled 状态；
//     引导 powercfg /h off（或 on）。
//   - pagefile：pagefile.sys 大小测量 + 控制面板跳转指引（不做迁移）。
//   - winsxs：WinSxS 组件存储分析走后台异步（DISM 几十秒到几分钟），本包提供
//     StartWinSxSAnalyze 非阻塞触发 + WinSxSResult 缓存读取；执行引导
//     Dism.exe /online /Cleanup-Image /StartComponentCleanup（不带 /ResetBase）。
//   - wsl2vhdx：WSL2 / Docker Desktop / Hyper-V 的 .vhdx 虚拟磁盘发现 + 测量。
//     虚拟盘只涨不缩：Linux 内删文件不释放宿主机空间。本条目只测量并给出
//     收缩引导（先 wsl --shutdown 再 DISM /Optimize-VHD），同样不代为执行。
package slim

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// ItemID 是瘦身条目标识。
type ItemID string

const (
	ItemHibernation ItemID = "hibernation"
	ItemPagefile    ItemID = "pagefile"
	ItemWinSxS      ItemID = "winsxs"
	ItemWSL2VHDX    ItemID = "wsl2vhdx"
)

// Item 是一个瘦身条目（对齐 light-c SlimItemStatus 精简版）。
type Item struct {
	ID          ItemID `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Warning     string `json:"warning"`
	SizeBytes   int64  `json:"sizeBytes,omitempty"`
	StatusText  string `json:"statusText"`
	// Guide 是官方命令原文（measure_only 语义：只复制不执行）。
	Guide string `json:"guide"`
	// Analyzing 为 true 表示后台分析中（仅 winsxs）；结果经事件推送。
	Analyzing bool `json:"analyzing"`
	// VHDs 是发现的虚拟磁盘清单（wsl2vhdx 条目，其余条目为空）。
	VHDs []VHDDisk `json:"vhds,omitempty"`
}

// VHDDisk 是一块发现的虚拟磁盘：路径与宿主机文件当前占用大小。
// 虚拟盘内已删除的文件不释放宿主空间（只涨不缩），需压缩回收。
type VHDDisk struct {
	Path      string `json:"path"`
	SizeBytes int64  `json:"sizeBytes"`
}

// WinSxSResult 是 WinSxS 后台分析的结果缓存。
type WinSxSResult struct {
	AnalyzedAt time.Time `json:"analyzedAt"`
	StatusText string    `json:"statusText"`
	SizeBytes  int64     `json:"sizeBytes,omitempty"`
	OK         bool      `json:"ok"`
}

// ErrUnsupported 非 Windows 平台。
var ErrUnsupported = errors.New("slim: only supported on Windows")

// isVHDFile 判断文件名是否为虚拟磁盘扩展名（大小写不敏感）。
func isVHDFile(name string) bool {
	lower := strings.ToLower(name)
	return strings.HasSuffix(lower, ".vhdx") || strings.HasSuffix(lower, ".vhd")
}

// scanVHDs 递归扫描给定根目录，收集所有虚拟磁盘（路径 + 大小，按大小降序）。
// 单根目录不存在或不可读时静默跳过；单文件 stat 失败跳过。跨平台逻辑，
// Windows 根目录由平台文件计算后传入，便于非 Windows 平台直接单测。
func scanVHDs(roots []string) []VHDDisk {
	var found []VHDDisk
	seen := make(map[string]struct{}, 16)
	for _, root := range roots {
		_ = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
			if err != nil {
				return nil // 不可读的子树整体跳过
			}
			if !info.IsDir() && isVHDFile(path) {
				if _, dup := seen[path]; dup {
					return nil
				}
				seen[path] = struct{}{}
				found = append(found, VHDDisk{Path: path, SizeBytes: info.Size()})
			}
			return nil
		})
	}
	sort.Slice(found, func(i, j int) bool {
		if found[i].SizeBytes != found[j].SizeBytes {
			return found[i].SizeBytes > found[j].SizeBytes
		}
		return found[i].Path < found[j].Path
	})
	return found
}

// analyzeMu 串行化 DISM 分析：并发触发第二个 DISM 会同时扫组件存储（light-c 同款防护）。
var (
	analyzeMu        sync.Mutex
	analyzeRunning   bool
	analyzeCancel    context.CancelFunc
	analyzeCancelled bool // 用户主动取消：缓存过期时不再自动重启分析，须用户显式重试
	lastWinSxS       WinSxSResult
)

// CancelWinSxSAnalyze 中断后台 DISM 分析。取消后不更新缓存、不回调 onDone，
// 保留上次分析结果；无分析在跑时返回 false。
func CancelWinSxSAnalyze() bool {
	analyzeMu.Lock()
	defer analyzeMu.Unlock()
	if !analyzeRunning || analyzeCancel == nil {
		return false
	}
	analyzeCancelled = true
	analyzeCancel()
	return true
}
