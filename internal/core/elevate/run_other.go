//go:build !darwin && !linux && !windows

package elevate

import "context"

// Run 在其他平台明确拒绝：不提供无审核的回退提权路径。
func Run(_ context.Context, _ []string) Result {
	return Result{Error: "此平台不支持提权执行"}
}
