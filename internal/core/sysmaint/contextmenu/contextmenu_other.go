//go:build !windows

package contextmenu

import "context"

// 非 Windows 平台无注册表（Windows 右键菜单是注册表机制）。

// Scan 返回空清单，不报错，便于前端显示「仅 Windows 支持」的明确提示。
func Scan(ctx context.Context) (ScanResult, error) {
	return ScanResult{Entries: []Entry{}}, nil
}

// Delete 不可用。
func Delete(reqs []DeleteRequest) DeleteResult {
	return DeleteResult{
		Details: make([]DeleteDetail, 0, len(reqs)),
		Message: "右键菜单清理仅支持 Windows",
	}
}

// BackupDir 不可用。
func BackupDir() (string, error) { return "", ErrUnsupported }
