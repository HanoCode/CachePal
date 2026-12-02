//go:build !windows

package process

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
)

// PSLister 用 ps 枚举进程，macOS 与 Linux 通用（字段对齐 dsh ProcessService）。
type PSLister struct{}

// portCommand 列出全部 TCP 监听端口，交给 procmon.ParsePorts 按 PID 聚合。
var portCommand = []string{"lsof", "-nP", "-iTCP", "-sTCP:LISTEN"}

// psOutput 执行 ps 并按列返回；user 列用于「仅结束当前用户进程」判定。
func psOutput(ctx context.Context, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, "ps", args...).Output()
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// List 返回进程清单。ps 行：user pid ppid pcpu rss etime args。
func (PSLister) List() ([]Info, error) {
	out, err := psOutput(context.Background(), "-axo", "user=,pid=,ppid=,pcpu=,rss=,etime=,args=")
	if err != nil {
		return nil, err
	}
	var result []Info
	for _, line := range strings.Split(out, "\n") {
		if info, ok := parsePSLine(line); ok {
			result = append(result, info)
		}
	}
	fillPorts(result, portCommand)
	return result, nil
}

// parsePSLine 解析一行 ps 输出；表头、空行与字段异常的行返回 ok=false。
// 独立成纯函数便于单测（fakePSLister 复用同一解析路径）。
func parsePSLine(line string) (Info, bool) {
	line = strings.TrimSpace(line)
	if line == "" {
		return Info{}, false
	}
	// ps 的列间空格数量不固定，不能按单个空格切分；args 里可能再有空白，
	// 先取固定的前六列，再把剩余部分作为完整命令行。
	parts := strings.Fields(line)
	if len(parts) < 7 {
		return Info{}, false
	}
	commandStart := 0
	for i := 0; i < 6; i++ {
		idx := strings.Index(line[commandStart:], parts[i])
		if idx < 0 {
			return Info{}, false
		}
		commandStart += idx + len(parts[i])
	}
	command := strings.TrimSpace(line[commandStart:])
	if command == "" {
		return Info{}, false
	}
	if len(parts) < 7 {
		return Info{}, false
	}
	pid, err1 := strconv.ParseInt(strings.TrimSpace(parts[1]), 10, 32)
	ppid, err2 := strconv.ParseInt(strings.TrimSpace(parts[2]), 10, 32)
	cpu, err3 := strconv.ParseFloat(strings.TrimSpace(parts[3]), 64)
	rssKB, err4 := strconv.ParseInt(strings.TrimSpace(parts[4]), 10, 64)
	if err1 != nil || err2 != nil || err3 != nil || err4 != nil {
		return Info{}, false // 头部行或异常行，跳过
	}
	return Info{
		User:      strings.TrimSpace(parts[0]),
		PID:       int32(pid),
		PPID:      int32(ppid),
		CPU:       cpu,
		RSS:       rssKB * 1024,
		StartTime: strings.TrimSpace(parts[5]),
		Command:   command,
	}, true
}

// selfPID 返回当前进程 PID（测试用于验证自身保护分支）。
func selfPID() int { return os.Getpid() }

// CurrentUser 返回当前属主名：优先 $USER，回退 os.Getuid 的名字查不到就空串。
// ps 输出的 user 列在 macOS 是短名（如 bws），$USER 与之一致。
func (PSLister) CurrentUser() string {
	if u := os.Getenv("USER"); u != "" {
		return u
	}
	return ""
}

// KillUser 结束指定 PID；仅当进程属主为当前用户时执行 SIGTERM。
// 属主信息由调用方从清单带来（KillRequest.User）；拿不到属主时拒绝（保守）。
func KillUser(req KillRequest, currentUser string) KillResult {
	// 保守：属主未知或与当前用户不一致 → 拒绝，不尝试。
	if currentUser == "" || req.User == "" || req.User != currentUser {
		return KillResult{Outcome: KillDenied, Message: "仅允许结束当前用户的进程"}
	}
	// CachePal 自身保护：结束自己会让托盘与窗口全部消失。
	if req.PID == int32(os.Getpid()) {
		return KillResult{Outcome: KillOwnCurrent, Message: "不能结束 CachePal 自身"}
	}
	proc, err := os.FindProcess(int(req.PID))
	if err != nil {
		return KillResult{Outcome: KillNotFound, Message: "进程不存在或已退出"}
	}
	// macOS/Linux 上 FindProcess 总是成功，signal 才验证存在与权限。
	// 实测（macOS 27）：不存在的 PID 返回 os.ErrProcessDone（"process already
	// finished"，errorString 非 SyscallError，ESRCH 被运行时翻译）；他人进程
	// 返回 SyscallError{EPERM}。两类都要分类，不能只查 SyscallError。
	if err := proc.Signal(syscall.SIGTERM); err != nil {
		if e, ok := err.(*os.SyscallError); ok {
			switch e.Err {
			case syscall.ESRCH:
				return KillResult{Outcome: KillNotFound, Message: "进程不存在或已退出"}
			case syscall.EPERM:
				return KillResult{Outcome: KillDenied, Message: "没有权限结束该进程"}
			}
			return KillResult{Outcome: KillFailed, Message: err.Error()}
		}
		// 非 SyscallError：Go 运行时把 ESRCH 翻译成了 ErrProcessDone；
		// 其余（如 usage）按失败处理。
		if errors.Is(err, os.ErrProcessDone) {
			return KillResult{Outcome: KillNotFound, Message: "进程不存在或已退出"}
		}
		return KillResult{Outcome: KillFailed, Message: err.Error()}
	}
	return KillResult{Outcome: KillOK, Message: fmt.Sprintf("已发送 SIGTERM 到 PID %d", req.PID)}
}

// defaultLister 返回 Unix 平台的 ps 枚举器（DefaultLister 的平台实现）。
func defaultLister() Lister { return PSLister{} }
