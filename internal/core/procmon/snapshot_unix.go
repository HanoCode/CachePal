//go:build !windows

package procmon

import (
	"context"
	"fmt"
	"os"
	"syscall"
)

var processCommand = []string{"ps", "-axo", "pid=,ppid=,stat=,command="}
var portCommand = []string{"lsof", "-nP", "-iTCP", "-sTCP:LISTEN"}

func parseProcessOutput(out []byte) []Process { return ParseProcesses(out) }

func terminate(_ context.Context, pid int) error {
	p, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	if err := p.Signal(syscall.SIGTERM); err != nil {
		return fmt.Errorf("终止进程 %d 失败: %w", pid, err)
	}
	return nil
}
