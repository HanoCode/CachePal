//go:build windows

package process

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/HanoCode/CachePal/internal/core/executil"
)

// TasklistLister 用 tasklist 枚举进程（无需管理员，仅当前会话可见性受限于权限）。
type TasklistLister struct{}

// portCommand 列出全部 TCP 监听端口，交给 procmon.ParsePorts 按 PID 聚合。
var portCommand = []string{"netstat", "-ano", "-p", "tcp"}

// List 解析 tasklist /fo csv /v 输出。CSV 列（/v）：
// "映像名","PID","会话名","会话号","内存","状态","用户名","CPU 时间","窗口标题"
func (TasklistLister) List() ([]Info, error) {
	out, err := executil.Run(context.Background(), 15*time.Second, "tasklist", "/fo", "csv", "/v")
	if err != nil {
		return nil, err
	}
	var result []Info
	lines := strings.Split(string(out), "\n")
	for i, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || i == 0 {
			continue // 首行是表头
		}
		fields := parseCSVLine(line)
		if len(fields) < 9 {
			continue
		}
		pid, err := strconv.ParseInt(strings.Trim(fields[1], `"`), 10, 32)
		if err != nil {
			continue
		}
		rss := parseWindowsMemory(fields[4])
		result = append(result, Info{
			User:    strings.Trim(fields[6], `"`), // "用户名" 形如 DOMAIN\user
			PID:     int32(pid),
			Command: strings.Trim(fields[0], `"`), // 映像名；完整命令行需 wmic，展示名够用
			RSS:     rss,
		})
	}
	fillPorts(result, portCommand)
	return result, nil
}

// CurrentUser 返回 USERNAME 环境变量；tasklist 用户名带 DOMAIN 前缀时由
// services 层做后缀匹配（见 process_dto 判定），这里只给裸名。
func (TasklistLister) CurrentUser() string {
	return userEnvName()
}

// KillUser 用 taskkill 结束 PID；属主不匹配或缺失一律拒绝（与 Unix 同策略）。
func KillUser(req KillRequest, currentUser string) KillResult {
	if currentUser == "" || req.User == "" || !sameWindowsUser(req.User, currentUser) {
		return KillResult{Outcome: KillDenied, Message: "仅允许结束当前用户的进程"}
	}
	if self, err := windowsSelfPID(); err == nil && req.PID == self {
		return KillResult{Outcome: KillOwnCurrent, Message: "不能结束 CachePal 自身"}
	}
	out, err := executil.Run(context.Background(), 10*time.Second, "taskkill", "/PID", strconv.Itoa(int(req.PID)))
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		// taskkill 对不存在进程返回错误且输出含「没有找到」；权限不足含「拒绝访问」。
		if strings.Contains(msg, "没有找到") || strings.Contains(msg, "not found") {
			return KillResult{Outcome: KillNotFound, Message: "进程不存在或已退出"}
		}
		if strings.Contains(msg, "拒绝访问") || strings.Contains(msg, "Access is denied") {
			return KillResult{Outcome: KillDenied, Message: "没有权限结束该进程"}
		}
		return KillResult{Outcome: KillFailed, Message: msg}
	}
	return KillResult{Outcome: KillOK, Message: fmt.Sprintf("已结束 PID %d", req.PID)}
}

// defaultLister 返回 Windows 平台的 tasklist 枚举器（DefaultLister 的平台实现）。
func defaultLister() Lister { return TasklistLister{} }
