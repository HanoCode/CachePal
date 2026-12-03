//go:build linux

package trash

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/HanoCode/CachePal/internal/core/executil"
)

// LinuxTrash 通过外部工具移入回收站。找不到工具时整体不可用，
// 绝不降级为硬删除；与 darwin/windows 后端语义一致。
type LinuxTrash struct{}

func New() Trash { return LinuxTrash{} }

// command 返回可用的回收站命令的绝对路径；没有则返回空串。
// 只在固定系统目录中查找（executil.Lookup），不读 PATH：回收站移动是删除
// 链路的一部分，不能被用户可写目录里的同名程序劫持。
func (LinuxTrash) command() string {
	for _, name := range []string{"gio", "trash-put"} {
		if path, err := executil.Lookup(name); err == nil && path != "" {
			return path
		}
	}
	return ""
}

func (t LinuxTrash) Name() string {
	if t.command() == "" {
		return "unavailable (no Linux trash tool)"
	}
	return "Linux trash"
}

func (t LinuxTrash) Available() bool { return t.command() != "" }

func (t LinuxTrash) Move(ctx context.Context, paths []string) ([]Entry, error) {
	tool := t.command()
	if tool == "" {
		return nil, errUnavailable
	}
	moved := make([]Entry, 0, len(paths))
	var moveErrs []string
	for _, original := range paths {
		name := filepath.Base(original)
		info, statErr := os.Stat(original)
		if statErr != nil {
			moveErrs = append(moveErrs, statErr.Error())
			continue
		}
		// tool 已经是绝对路径；参数原样传入，不经 shell。
		args := []string{"trash", original}
		if filepath.Base(tool) == "trash-put" {
			args = []string{original}
		}
		cmd := exec.CommandContext(ctx, tool, args...)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, nil, nil
		if err := cmd.Run(); err != nil {
			moveErrs = append(moveErrs, err.Error())
			continue
		}
		moved = append(moved, Entry{
			OriginalPath: original,
			TrashedName:  name,
			Size:         info.Size(),
			MovedAt:      time.Now().Format(time.RFC3339),
		})
	}
	if len(moveErrs) > 0 {
		return moved, &MoveError{Reasons: moveErrs}
	}
	return moved, nil
}

// errUnavailable 与既有平台的拒绝语义保持一致。
var errUnavailable = &MoveError{Reasons: []string{"no trash backend on this platform"}}
