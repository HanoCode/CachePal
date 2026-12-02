// Package procmon 提供只读的进程/端口诊断，以及受控的端口进程终止。
//
// 设计约束：
//   - 僵尸进程（Z 状态）已经退出，无法被 kill；只报告其父进程供用户处理。
//   - 端口扫描只覆盖 DefaultPorts 中的开发端口，不承担通用进程管理职责。
//   - 终止能力由服务层二次确认 + 重新校验后调用，本包不自带策略。
package procmon

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// DefaultPorts 是允许诊断与终止的常见本地开发端口。
var DefaultPorts = []int{3000, 5173, 8000}

// Process 是一条从进程表解析出的记录。
type Process struct {
	PID     int
	PPID    int
	State   string
	Name    string
	Command string
}

// Zombie 是一个 Z 状态进程及其父进程信息。
type Zombie struct {
	PID        int    `json:"pid"`
	PPID       int    `json:"ppid"`
	Name       string `json:"name"`
	ParentName string `json:"parentName"`
	Note       string `json:"note"`
}

// PortOwner 是占用某个受关注端口的进程。
type PortOwner struct {
	Port    int    `json:"port"`
	PID     int    `json:"pid"`
	Name    string `json:"name"`
	Address string `json:"address"`
}

// Snapshot 是一次诊断的结果。子项查询失败只记入 Errors，不影响其他部分。
type Snapshot struct {
	Zombies   []Zombie    `json:"zombies"`
	Ports     []PortOwner `json:"ports"`
	Errors    []string    `json:"errors"`
	CheckedAt time.Time   `json:"checkedAt"`
}

// Runner 注入命令执行，便于测试解析逻辑而不依赖真实系统命令。
type Runner func(ctx context.Context, name string, args ...string) ([]byte, error)

// Collector 按平台命令采集进程与端口信息。
type Collector struct {
	Run   Runner
	Ports []int
}

// New 返回使用真实系统命令的 Collector。
func New() *Collector {
	return &Collector{Run: defaultRun, Ports: DefaultPorts}
}

func defaultRun(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).Output()
}

// Snapshot 采集一次进程与端口状态。
func (c *Collector) Snapshot(ctx context.Context) Snapshot {
	out := Snapshot{
		Zombies:   []Zombie{},
		Ports:     []PortOwner{},
		Errors:    []string{},
		CheckedAt: time.Now(),
	}
	if c.Run == nil {
		out.Errors = append(out.Errors, "未配置命令执行器")
		return out
	}
	ports := c.Ports
	if ports == nil {
		ports = DefaultPorts
	}

	var procs []Process
	procOut, err := c.Run(ctx, processCommand[0], processCommand[1:]...)
	if err != nil {
		out.Errors = append(out.Errors, "进程枚举失败: "+err.Error())
	} else {
		procs = parseProcessOutput(procOut)
		out.Zombies = ZombiesFrom(procs)
	}

	// 端口扫描独立于进程枚举：ps 不可用时仍应能报告端口占用。
	portOut, perr := c.Run(ctx, portCommand[0], portCommand[1:]...)
	if perr != nil {
		out.Errors = append(out.Errors, "端口扫描失败: "+perr.Error())
	} else {
		owners := ParsePorts(portOut, ports)
		byPID := make(map[int]Process, len(procs))
		for _, p := range procs {
			byPID[p.PID] = p
		}
		for i := range owners {
			if p, ok := byPID[owners[i].PID]; ok && p.Name != "" {
				owners[i].Name = p.Name
			}
		}
		out.Ports = owners
	}
	return out
}

// ParseProcesses 解析 `ps -axo pid=,ppid=,stat=,command=` 的输出。
func ParseProcesses(out []byte) []Process {
	var procs []Process
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil || pid <= 0 {
			continue
		}
		ppid, err := strconv.Atoi(fields[1])
		if err != nil || ppid < 0 {
			continue
		}
		command := strings.Join(fields[3:], " ")
		name := ""
		if first := strings.Fields(command); len(first) > 0 {
			name = filepath.Base(strings.Trim(first[0], `"'`))
		}
		procs = append(procs, Process{
			PID:     pid,
			PPID:    ppid,
			State:   fields[2],
			Name:    name,
			Command: command,
		})
	}
	return procs
}

// ZombiesFrom 挑出 Z 状态进程，并补上父进程名。
func ZombiesFrom(procs []Process) []Zombie {
	byPID := make(map[int]Process, len(procs))
	for _, p := range procs {
		byPID[p.PID] = p
	}
	var out []Zombie
	for _, p := range procs {
		if !strings.HasPrefix(p.State, "Z") {
			continue
		}
		parent := "未知"
		if pp, ok := byPID[p.PPID]; ok && pp.Name != "" {
			parent = pp.Name
		}
		out = append(out, Zombie{
			PID:        p.PID,
			PPID:       p.PPID,
			Name:       p.Name,
			ParentName: parent,
			Note:       "僵尸进程已退出，无法直接终止；请重启或等待其父进程回收",
		})
	}
	return out
}

// ParsePorts 同时支持 lsof -nP -iTCP -sTCP:LISTEN 与 netstat -ano -p tcp 的输出。
// allowed 为 nil 时返回全部监听端口；传空切片表示不匹配任何端口。
func ParsePorts(out []byte, allowed []int) []PortOwner {
	allPorts := allowed == nil
	want := make(map[int]bool, len(allowed))
	for _, p := range allowed {
		want[p] = true
	}
	var outOwners []PortOwner
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 5 {
			continue
		}
		var pid int
		var addr, name string
		switch {
		// netstat: Proto Local Foreign State PID
		case (fields[0] == "TCP" || fields[0] == "TCP6" || fields[0] == "TCPv6") &&
			strings.HasPrefix(strings.ToUpper(fields[3]), "LISTEN"):
			p, err := strconv.Atoi(fields[4])
			if err != nil {
				continue
			}
			pid, addr, name = p, fields[1], ""
		// lsof: COMMAND PID USER FD TYPE DEVICE SIZE/OFF NODE NAME
		case len(fields) >= 9 && fields[1] != "PID":
			p, err := strconv.Atoi(fields[1])
			if err != nil {
				continue
			}
			// lsof 的 NAME 列形如 "TCP 127.0.0.1:3000 (LISTEN)"，
			// 末尾的 (LISTEN) 会自成一个字段，从后往前找地址更稳。
			addr = ""
			for i := len(fields) - 1; i >= 0; i-- {
				if strings.Contains(fields[i], ":") {
					addr = fields[i]
					break
				}
			}
			pid, name = p, fields[0]
		default:
			continue
		}
		port := portFromAddress(addr)
		if !allPorts && !want[port] {
			continue
		}
		outOwners = append(outOwners, PortOwner{Port: port, PID: pid, Name: name, Address: addr})
	}
	return outOwners
}

func portFromAddress(addr string) int {
	i := strings.LastIndex(addr, ":")
	if i < 0 || i == len(addr)-1 {
		return 0
	}
	s := addr[i+1:]
	if j := strings.IndexAny(s, " (["); j >= 0 {
		s = s[:j]
	}
	port, err := strconv.Atoi(s)
	if err != nil {
		return 0
	}
	return port
}

// Terminate 向目标进程发送 SIGTERM（Windows 为 taskkill，不含 /T）。
func (c *Collector) Terminate(ctx context.Context, pid int) error {
	if pid <= 1 {
		return fmt.Errorf("拒绝终止系统进程 %d", pid)
	}
	return terminate(ctx, pid)
}
