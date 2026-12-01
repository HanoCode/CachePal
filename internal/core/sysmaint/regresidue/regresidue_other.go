//go:build !windows

package regresidue

// 非 Windows 平台无注册表（docs/sysmaint-design.md §3.5）。

// Scan 返回空清单。
func Scan() ([]Entry, error) { return []Entry{}, nil }

// ExportBackup 不可用。
func ExportBackup(entries []Entry, backupDir string) (string, error) {
	return "", ErrUnsupported
}

// DeleteAll 不可用。
func DeleteAll(entries []Entry) DeleteResult {
	return DeleteResult{OK: false, Message: "注册表清理仅支持 Windows"}
}
