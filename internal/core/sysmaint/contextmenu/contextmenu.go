// Package contextmenu 提供 Windows 注册表右键菜单残留的扫描与删除（系统维护模块；
// 参考 temp/light-c/src-tauri/src/scanner/context_menu.rs；平台实现在 _windows/_other 文件）。
//
// 安全声明（对齐 light-c 原文 + CachePal sysmaint 惯例）：
//  1. 扫描只读：不修改任何注册表键值；
//  2. 三态判定：只有「能提出路径、文件确实不在」才算失效；COM 处理器判不出一律 Unknown；
//  3. 范围收敛：只扫 shell / shellex\ContextMenuHandlers 的固定位置，删除需过白名单；
//  4. 真实备份：删除前 reg.exe export 逐键导出，任一键失败整批拒绝（fail-closed）；
//  5. 现查拒绝：删除时重新读取条目并复判，软件已重装/目标存在则拒绝。
//
// 注册表键无法进回收站，等价实现是「备份先行 + backup_ledger 登记 + 备份失败整批拒绝」。
package contextmenu

import "fmt"

// ExeStatus 是目标程序三态判定结果。
type ExeStatus string

const (
	ExeOK      ExeStatus = "ok"      // 提到了路径，文件也在
	ExeMissing ExeStatus = "missing" // 提到了路径，但文件已经不在 —— 只有这一种算失效
	ExeUnknown ExeStatus = "unknown" // 提不出可判定的路径，无从判断
)

// Entry 是一条右键菜单条目。
type Entry struct {
	ID                string    `json:"id"` // regRoot + "||" + regSubpath
	DisplayName       string    `json:"displayName"`
	KeyName           string    `json:"keyName"`
	RegistryPath      string    `json:"registryPath"`
	RegRoot           string    `json:"regRoot"` // HKCU | HKLM
	RegSubpath        string    `json:"regSubpath"`
	Scope             string    `json:"scope"` // file | folder | background | drive | library
	IconPath          string    `json:"iconPath,omitempty"`
	Command           string    `json:"command,omitempty"`
	ExePath           string    `json:"exePath,omitempty"`
	ExeStatus         ExeStatus `json:"exeStatus"`
	NeedsAdmin        bool      `json:"needsAdmin"`
	IsSystemProtected bool      `json:"isSystemProtected"`
	RiskLevel         string    `json:"riskLevel"` // safe | caution | danger
}

// ScanResult 是扫描结果。
type ScanResult struct {
	Entries        []Entry `json:"entries"`
	InvalidCount   int     `json:"invalidCount"`
	ScanDurationMS int64   `json:"scanDurationMs"`
}

// DeleteRequest 是单条删除请求。前端只回传 id/root/subpath，服务端必须自行校验。
type DeleteRequest struct {
	ID         string `json:"id"`
	RegRoot    string `json:"regRoot"`
	RegSubpath string `json:"regSubpath"`
}

// DeleteDetail 是单条删除结果。
type DeleteDetail struct {
	ID      string `json:"id"`
	Success bool   `json:"success"`
	Error   string `json:"error,omitempty"`
}

// DeleteResult 是一批删除的结果。
type DeleteResult struct {
	DeletedCount int            `json:"deletedCount"`
	FailedCount  int            `json:"failedCount"`
	Details      []DeleteDetail `json:"details"`
	BackupReg    string         `json:"backupReg,omitempty"` // 合并备份 .reg，双击可导入恢复
	Message      string         `json:"message,omitempty"`
}

// ErrUnsupported 表示非 Windows 平台。
var ErrUnsupported = fmt.Errorf("contextmenu: only supported on Windows")
