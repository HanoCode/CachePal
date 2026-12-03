//go:build darwin

package openpath

import (
	"os/exec"
)

// openBin 是 macOS 系统自带的 open(1)，固定绝对路径，避免 PATH 劫持。
const openBin = "/usr/bin/open"

// Open 打开或定位路径。不经过 shell：路径作为单独 argv 传入。
func Open(path string, kind Kind) error {
	clean, err := Validate(path, kind)
	if err != nil {
		return err
	}
	var args []string
	switch kind {
	case Reveal:
		args = []string{"-R", clean}
	default:
		args = []string{clean}
	}
	cmd := exec.Command(openBin, args...)
	// Start 而非 Run：访达接管后本进程无需等待，后台回收避免僵尸。
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
