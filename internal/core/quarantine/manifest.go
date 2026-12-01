// Package quarantine 实现 AI 会话等高价值数据的自有隔离区。
//
// 与缓存类数据（走系统回收站，见 internal/core/trash）不同，会话被「移动」到
// ~/.cachepal/quarantine/YYYY-MM-DD/<entryID>/，并写 manifest 记录原始路径、
// 会话 ID、消息条数、附件引用数、总大小与逐文件 sha256，保留期内可 Restore，
// 期满后由用户 Purge（默认再转入系统回收站，永久删除需显式选择）。
//
// 本包从不 unlink 原始数据：同卷用 rename，跨卷用「复制 → 逐文件校验 sha256 →
// 移除源」。确认流程由 Plan / Confirmation 在结构上强制：Execute 只处理确认里
// 点名、且 digest 与计划一致的会话。
package quarantine

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// BoundaryNotice 是会话管理入口必须展示的数据边界声明（UI 与 CLI 共用）。
const BoundaryNotice = "会话数据只在本机内移动和保存，不会上传或离开本机，除非你显式导出。"

// ManifestVersion 是 manifest.json 的结构版本，结构变化时递增。
const ManifestVersion = 1

// State 是一个隔离条目的生命周期状态。
type State string

const (
	// StateMoving 表示正在移动：manifest 先于数据落盘，崩溃后可据此回滚或续做。
	StateMoving      State = "moving"
	StateQuarantined State = "quarantined"
	StateRestored    State = "restored"
	StatePurged      State = "purged"
	// StateFailed 表示移动中途失败且已回滚，数据仍在原路径。
	StateFailed State = "failed"
)

// FileRecord 是隔离条目内单个文件的指纹。目录本身不记录，只记录其中的文件。
type FileRecord struct {
	// RelPath 相对于所属 ArtifactRecord 的根；根本身是文件时为 "."。
	RelPath string `json:"rel"`
	Size    int64  `json:"size"`
	Mode    uint32 `json:"mode"`
	// SHA256 为空表示符号链接（只记录 LinkTarget，不跟随）。
	SHA256     string `json:"sha256,omitempty"`
	LinkTarget string `json:"link,omitempty"`
}

// ArtifactRecord 是一个被移动的顶层路径（文件或目录）。
type ArtifactRecord struct {
	OriginalPath string `json:"original"`
	// StoredPath 相对于条目目录（entry dir），不含绝对路径，便于整体迁移隔离区。
	StoredPath string       `json:"stored"`
	Role       string       `json:"role"`
	IsDir      bool         `json:"isDir"`
	Files      []FileRecord `json:"files"`
}

// Manifest 是隔离条目的完整台账，保存在条目目录下的 manifest.json。
type Manifest struct {
	Version   int       `json:"version"`
	EntryID   string    `json:"entryId"`
	PlanID    string    `json:"planId"`
	SessionID string    `json:"sessionId"`
	Agent     string    `json:"agent"`
	Project   string    `json:"project"`
	MovedAt   time.Time `json:"movedAt"`
	ExpiresAt time.Time `json:"expiresAt"`
	State     State     `json:"state"`

	MessageCount   int   `json:"messageCount"`
	AttachmentRefs int   `json:"attachmentRefs"`
	TotalBytes     int64 `json:"totalBytes"`
	FileCount      int   `json:"fileCount"`

	Artifacts []ArtifactRecord `json:"artifacts"`
	// IndexRefs 是引用该会话但不被移动的外部索引（如 Codex session_index.jsonl）。
	// 隔离后这些索引可能指向缺失文件，Restore 后恢复一致。
	IndexRefs []string `json:"indexRefs,omitempty"`
	// Note 记录失败或回滚原因。
	Note string `json:"note,omitempty"`
}

const manifestName = "manifest.json"

// writeManifest 原子写入：先写临时文件再 rename，避免半截 manifest。
func writeManifest(entryDir string, m *Manifest) error {
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	tmp := filepath.Join(entryDir, manifestName+".tmp")
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(entryDir, manifestName))
}

func readManifest(entryDir string) (*Manifest, error) {
	raw, err := os.ReadFile(filepath.Join(entryDir, manifestName))
	if err != nil {
		return nil, err
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("manifest %s 损坏: %w", entryDir, err)
	}
	if m.Version != ManifestVersion {
		return nil, fmt.Errorf("manifest %s 版本 %d 不受支持", entryDir, m.Version)
	}
	return &m, nil
}
