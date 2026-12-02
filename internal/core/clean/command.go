package clean

import (
	"context"
	"os/exec"
)

// CommandRunner 执行规则声明的 argv。实现不得经过 shell，也不得把规则文本
// 拼成命令行；默认实现直接使用 exec.CommandContext。
type CommandRunner interface {
	Run(ctx context.Context, argv []string) ([]byte, error)
}

type execCommandRunner struct{}

func (execCommandRunner) Run(ctx context.Context, argv []string) ([]byte, error) {
	return exec.CommandContext(ctx, argv[0], argv[1:]...).CombinedOutput()
}
