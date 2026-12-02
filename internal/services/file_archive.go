package services

import (
	"os"
	"path/filepath"
	"time"

	"github.com/HanoCode/CachePal/internal/core/archive"
)

// FileArchiveDTO 是一个可归档的旧文件（只读预览）。
type FileArchiveDTO struct {
	Path      string `json:"path"`
	Name      string `json:"name"`
	SizeBytes int64  `json:"sizeBytes"`
	ModTime   string `json:"modTime"`
}

// FileArchivePreviewDTO 是旧文件归档预览。
type FileArchivePreviewDTO struct {
	Enabled    bool             `json:"enabled"`
	ColdRoot   string           `json:"coldRoot"`
	MinAgeDays int              `json:"minAgeDays"`
	Files      []FileArchiveDTO `json:"files"`
	Note       string           `json:"note"`
}

// FileArchiveResultDTO 报告一次归档执行：只压缩，不删除原文件。
type FileArchiveResultDTO struct {
	Archived []string `json:"archived"` // 归档产物路径
	Skipped  []string `json:"skipped"`
	Errors   []string `json:"errors"`
}

// fileArchiveColdRoot 返回通用旧文件归档冷根目录，必须在 deny-list 中。
func fileArchiveColdRoot() string {
	if home := homeDir(); home != "" {
		return filepath.Join(home, ".cachepal", "files_archived")
	}
	return ""
}

// fileArchiveRoots 默认扫描的三个用户目录；只取存在的路径。
func fileArchiveRoots() []string {
	home := homeDir()
	if home == "" {
		return nil
	}
	roots := []string{}
	for _, name := range []string{"Desktop", "Documents", "Downloads"} {
		p := filepath.Join(home, name)
		if fi, err := os.Stat(p); err == nil && fi.IsDir() {
			roots = append(roots, p)
		}
	}
	return roots
}

// FileArchivePreview 发现长期未访问的旧文档，返回只读预览。默认关闭时
// Enabled=false，但仍返回候选，让用户在设置里开启前就能看到效果。
func (t *TaskService) FileArchivePreview() FileArchivePreviewDTO {
	st := t.settings()
	enabled := st != nil && st.FileArchiveEnabled
	policy := archive.DefaultGenericPolicy()
	if st != nil && st.FileArchiveMinAgeDays > 0 {
		policy.MinAgeDays = st.FileArchiveMinAgeDays
	}
	out := FileArchivePreviewDTO{
		Enabled:    enabled,
		ColdRoot:   fileArchiveColdRoot(),
		MinAgeDays: policy.MinAgeDays,
		Files:      []FileArchiveDTO{},
		Note:       "归档只压缩生成副本，原文件仍保留；归档目录受保护，不会被扫描清理。",
	}
	deny := []string{"~/.cachepal/files_archived", "~/.cachepal/histories_archived", "~/.cachepal/quarantine"}
	for _, f := range archive.SelectGeneric(fileArchiveRoots(), deny, policy, time.Now(), 50) {
		out.Files = append(out.Files, FileArchiveDTO{
			Path: f.Path, Name: filepath.Base(f.Path),
			SizeBytes: f.Size, ModTime: f.ModTime.Format(time.RFC3339),
		})
	}
	return out
}

// FileArchive 把给定路径压缩到冷目录并逐个 Verify，返回归档位置。
// 安全边界：绝不删除、覆盖原文件；目标已存在时跳过（幂等）。
func (t *TaskService) FileArchive(paths []string) FileArchiveResultDTO {
	res := FileArchiveResultDTO{Archived: []string{}, Skipped: []string{}, Errors: []string{}}
	st := t.settings()
	if st == nil || !st.FileArchiveEnabled {
		res.Errors = append(res.Errors, "file archive is disabled in settings")
		return res
	}
	root := fileArchiveColdRoot()
	if root == "" {
		res.Errors = append(res.Errors, "archive root unavailable")
		return res
	}
	policy := archive.DefaultGenericPolicy()
	if st.FileArchiveMinAgeDays > 0 {
		policy.MinAgeDays = st.FileArchiveMinAgeDays
	}
	deny := []string{"~/.cachepal/files_archived", "~/.cachepal/histories_archived", "~/.cachepal/quarantine"}
	// 只接受预览中出现过的路径，防止前端篡改传入任意文件。
	allowed := map[string]bool{}
	for _, f := range archive.SelectGeneric(fileArchiveRoots(), deny, policy, time.Now(), 50) {
		allowed[f.Path] = true
	}
	for _, p := range paths {
		if !allowed[p] {
			res.Skipped = append(res.Skipped, p+" (not eligible)")
			continue
		}
		fi, err := os.Stat(p)
		if err != nil || fi.IsDir() {
			res.Errors = append(res.Errors, p+" (stat failed or is a directory)")
			continue
		}
		dst := archive.GenericArchivePath(root, p, fi.ModTime())
		if _, err := os.Stat(dst); err == nil {
			res.Skipped = append(res.Skipped, p+" (already archived)")
			continue
		}
		if _, err := archive.Archive(p, dst); err != nil {
			res.Errors = append(res.Errors, p+": "+err.Error())
			continue
		}
		if err := archive.Verify(dst); err != nil {
			res.Errors = append(res.Errors, dst+": verify failed: "+err.Error())
			continue
		}
		res.Archived = append(res.Archived, dst)
	}
	return res
}
