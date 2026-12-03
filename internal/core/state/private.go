// Package state 的私有文件写入。
//
// CachePal 的本地持久化（扫描缓存、趋势快照、清理历史、规则命中率等）记录了
// 用户目录结构、来源体量与绝对路径。这些数据属于「本机其他账户不该读到」的
// 一类：多账户 Mac 或共享开发机上，同机普通用户能读 ~/Library/Application
// Support 下权限过宽的文件。
//
// 因此这里提供唯一的写入入口：目录 0700、文件 0600、先写临时文件再 rename，
// 避免半截文件，也避免 umask 放大的权限残留。
package state

import (
	"os"
	"path/filepath"
)

// PrivateDirPerm 是 CachePal 自建目录的权限：仅属主可读写/进入。
const PrivateDirPerm os.FileMode = 0o700

// PrivateFilePerm 是本机持久化文件的权限：仅属主可读写。
const PrivateFilePerm os.FileMode = 0o600

// WritePrivate 原子写入一份仅属主可读的文件，并按需创建 0700 父目录。
//
// 临时文件与最终文件都显式 Chmod，而不是依赖 umask：os.CreateTemp 默认 0600，
// 但 WriteFile 受 umask 影响，统一 Chmod 能让两种路径结果一致。
func WritePrivate(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, PrivateDirPerm); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = tmp.Close(); _ = os.Remove(tmpName) }
	if err := tmp.Chmod(PrivateFilePerm); err != nil {
		cleanup()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	// rename 之后补一次 Chmod：覆盖目标文件已存在且权限过宽的旧文件。
	return os.Chmod(path, PrivateFilePerm)
}
