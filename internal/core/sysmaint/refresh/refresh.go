// Package refresh 提供有明确边界的系统缓存刷新动作。
// 每个动作都是用户显式触发的单条命令；不删除文件，不修改用户配置，
// 失败时返回可读原因，由服务层展示。
package refresh

import (
	"context"
	"errors"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/HanoCode/CachePal/internal/core/executil"
)

// Action 是一个可执行的刷新动作。
type Action struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Detail  string `json:"detail"`
	Command string `json:"command"` // 仅展示，实际执行走 CommandFor
}

// Result 是一次执行结果。
type Result struct {
	ID      string `json:"id"`
	OK      bool   `json:"ok"`
	Message string `json:"message"`
}

// DiskHealth 是磁盘健康与优化的只读评估。
type DiskHealth struct {
	Status    string `json:"status"` // Healthy / Warning / Unhealthy / Unknown
	Detail    string `json:"detail"`
	Optimized string `json:"optimized"` // 只读建议：trim / reindex / none
}

const timeout = 30 * time.Second

// Actions 返回当前平台的刷新动作清单；命令字符串只用于展示。
func Actions() []Action {
	switch runtime.GOOS {
	case "darwin":
		return []Action{
			{ID: "dns", Name: "刷新 DNS 缓存", Detail: "重建 macOS DNS 解析缓存，网络短暂波动属正常", Command: "sudo dscacheutil -flushcache; sudo killall -HUP mDNSResponder"},
			{ID: "quicklook", Name: "刷新 QuickLook 预览", Detail: "重置预览生成器，用于修复缩略图异常", Command: "qlmanage -r"},
			{ID: "icons", Name: "重建图标缓存", Detail: "重启 Dock 以重建图标服务缓存，Dock 会短暂重启", Command: "killall Dock"},
		}
	case "windows":
		return []Action{
			{ID: "dns", Name: "刷新 DNS 缓存", Detail: "执行 ipconfig /flushdns，无需管理员", Command: "ipconfig /flushdns"},
			{ID: "arp", Name: "清除 ARP 缓存", Detail: "执行 netsh interface ip delete arpcache，需管理员", Command: "netsh interface ip delete arpcache"},
		}
	default:
		return nil
	}
}

// CommandFor 按稳定 ID 返回 argv，前端不能传任意命令。
func CommandFor(id string) ([]string, error) {
	switch runtime.GOOS + ":" + id {
	case "darwin:dns":
		// dscacheutil 无需管理员，mDNSResponder HUP 通常需要；两项分别执行。
		return []string{"/usr/sbin/dscacheutil", "-flushcache"}, nil
	case "darwin:quicklook":
		return []string{"/usr/bin/qlmanage", "-r"}, nil
	case "darwin:icons":
		return []string{"/usr/bin/killall", "Dock"}, nil
	case "windows:dns":
		return []string{"ipconfig", "/flushdns"}, nil
	case "windows:arp":
		return []string{"netsh", "interface", "ip", "delete", "arpcache"}, nil
	default:
		return nil, errors.New("未知或当前平台不支持的刷新项")
	}
}

// Run 执行一个刷新动作。DNS 的 mDNSResponder HUP 是独立补充步骤，失败不影响主步骤。
func Run(ctx context.Context, id string) Result {
	argv, err := CommandFor(id)
	if err != nil {
		return Result{ID: id, Message: err.Error()}
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	// 固定系统目录解析 argv[0]：刷新命令来自内置白名单，不得经 PATH 查找。
	out, err := executil.Run(cctx, timeout, argv[0], argv[1:]...)
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return Result{ID: id, Message: msg}
	}
	// macOS DNS：第二步需要管理员，失败时保留第一步成功的事实并提示。
	if runtime.GOOS == "darwin" && id == "dns" {
		cctx2, cancel2 := context.WithTimeout(ctx, timeout)
		defer cancel2()
		if out2, err2 := exec.CommandContext(cctx2, "/usr/bin/killall", "-HUP", "mDNSResponder").CombinedOutput(); err2 != nil {
			return Result{ID: id, OK: true, Message: "DNS 缓存已刷新；mDNSResponder 重载需要管理员权限：" + strings.TrimSpace(string(out2))}
		}
	}
	return Result{ID: id, OK: true, Message: "已完成"}
}
