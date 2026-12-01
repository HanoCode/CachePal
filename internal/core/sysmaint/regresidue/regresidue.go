// Package regresidue 提供注册表文件关联残留的扫描与删除（系统维护模块，
// docs/sysmaint-design.md §3.5；仅 Windows——平台实现在 _windows/_other 文件）。
//
// 安全声明（对齐 light-c registry.rs 原文）：
//  1. 只读扫描：扫描阶段绝不修改任何注册表键值；
//  2. 铁证条件：关联 exe 不存在 + 非系统路径 + 非系统进程，三项全部满足才输出；
//  3. 范围收敛：只扫 HKCR\Applications（文件关联残留），不碰系统关键区域；
//  4. 真实备份：删除前 reg.exe export 生成可恢复的 .reg 文件；
//  5. 用户确认：所有删除需明确勾选。
//
// 注册表键无法进回收站——本模块的等价实现是「备份先行 + backup_ledger 登记 +
// 备份失败整批拒绝」。
package regresidue

import (
	"fmt"
)

// Entry 是一条残留（按 exe 合并：同一 exe 的多个应用键进 RelatedPaths）。
type Entry struct {
	Path           string   `json:"path"`           // 主键路径（HKCR\Applications\<name>）
	Name           string   `json:"name"`           // 应用键名
	AssociatedPath string   `json:"associatedPath"` // 提取并展开后的 exe 路径
	Issue          string   `json:"issue"`          // 用户可见的原因说明
	RelatedPaths   []string `json:"relatedPaths,omitempty"`
}

// DeleteOutcome 分类删除结果。
type DeleteOutcome string

const (
	DeleteOK       DeleteOutcome = "ok"
	DeleteFailed   DeleteOutcome = "failed"
	DeleteNotFound DeleteOutcome = "not_found"
)

// DeleteResult 是一批删除的结果。
type DeleteResult struct {
	OK        bool   `json:"ok"`
	BackupReg string `json:"backupReg,omitempty"` // 备份 .reg 文件路径（恢复：双击导入）
	Message   string `json:"message,omitempty"`
}

// ErrUnsupported 非 Windows 平台。
var ErrUnsupported = fmt.Errorf("regresidue: only supported on Windows")
