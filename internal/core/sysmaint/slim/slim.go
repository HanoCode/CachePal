// Package slim 提供系统瘦身条目的测量与引导（系统维护模块，docs/sysmaint-design.md §3.6）。
//
// 硬约束（docs/sysmaint-design.md §1 约束 4）：**清理与开关类命令一律不执行**——
// powercfg / StartComponentCleanup 只出现在 Guide 字段（官方命令原文，用户复制后
// 自行执行）。唯一的执行调用是 DISM 的 /AnalyzeComponentStore——它是**只读分析**，
// 不修改任何系统状态，用于获取组件存储可回收大小（light-c 同款）。
//
// 三条目（对齐 light-c system_slim）：
//   - hibernation：hiberfil.sys 存在性与大小 + 注册表 HibernateEnabled 状态；
//     引导 powercfg /h off（或 on）。
//   - pagefile：pagefile.sys 大小测量 + 控制面板跳转指引（不做迁移）。
//   - winsxs：WinSxS 组件存储分析走后台异步（DISM 几十秒到几分钟），本包提供
//     StartWinSxSAnalyze 非阻塞触发 + WinSxSResult 缓存读取；执行引导
//     Dism.exe /online /Cleanup-Image /StartComponentCleanup（不带 /ResetBase）。
package slim

import (
	"context"
	"errors"
	"sync"
	"time"
)

// ItemID 是瘦身条目标识。
type ItemID string

const (
	ItemHibernation ItemID = "hibernation"
	ItemPagefile    ItemID = "pagefile"
	ItemWinSxS      ItemID = "winsxs"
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
