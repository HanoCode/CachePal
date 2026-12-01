package services

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/HanoCode/CachePal/internal/core/guard"
	"github.com/HanoCode/CachePal/internal/core/procmon"
)

// ProcessDiagnosticsDTO 是前端展示的进程/端口诊断结果。
type ProcessDiagnosticsDTO struct {
	Zombies   []procmon.Zombie    `json:"zombies"`
	Ports     []procmon.PortOwner `json:"ports"`
	Errors    []string            `json:"errors"`
	CheckedAt string              `json:"checkedAt"`
}

// TerminateResultDTO 是一次受控终止的结果。
type TerminateResultDTO struct {
	OK      bool   `json:"ok"`
	Message string `json:"message"`
}

// ProcessDiagnostics 返回只读诊断。查询失败逐项记入 Errors，不抛错。
func (t *TaskService) ProcessDiagnostics() ProcessDiagnosticsDTO {
	snap := procmon.New().Snapshot(t.ctx)
	return ProcessDiagnosticsDTO{
		Zombies:   snap.Zombies,
		Ports:     snap.Ports,
		Errors:    snap.Errors,
		CheckedAt: snap.CheckedAt.Format(time.RFC3339),
	}
}

// TerminatePortProcess 终止占用白名单端口的进程。
// 必须显式二次确认（confirm=true），且在终止前重新校验 PID 仍占用该端口，
// 避免 PID 复用导致误杀。AI agent 进程、系统进程与应用自身一律拒绝。
func (t *TaskService) TerminatePortProcess(pid int, port int, confirm bool) TerminateResultDTO {
	snap := procmon.New().Snapshot(t.ctx)
	msg, _ := terminationGuard(confirm, pid, port, os.Getpid(), snap)
	if msg != "" {
		return TerminateResultDTO{Message: msg}
	}
	if err := procmon.New().Terminate(t.ctx, pid); err != nil {
		return TerminateResultDTO{Message: err.Error()}
	}
	return TerminateResultDTO{
		OK:      true,
		Message: fmt.Sprintf("已终止占用端口 %d 的进程 %d", port, pid),
	}
}

// terminationGuard 返回空字符串表示放行，否则返回拒绝原因。
// 独立成纯函数，便于在没有真实进程的情况下测试全部闸门。
func terminationGuard(confirm bool, pid, port, selfPID int, snap procmon.Snapshot) (string, string) {
	if !confirm {
		return "需要用户二次确认后才能终止进程", ""
	}
	allowed := false
	for _, p := range procmon.DefaultPorts {
		if p == port {
			allowed = true
			break
		}
	}
	if !allowed {
		return fmt.Sprintf("端口 %d 不在允许列表（3000/5173/8000）", port), ""
	}
	if pid <= 1 || pid == selfPID {
		return "拒绝终止系统进程或应用自身", ""
	}

	name := ""
	found := false
	for _, o := range snap.Ports {
		if o.PID == pid && o.Port == port {
			found, name = true, o.Name
			break
		}
	}
	if !found {
		return fmt.Sprintf("进程 %d 已不再占用端口 %d，未执行终止", pid, port), ""
	}

	lower := strings.ToLower(name)
	for _, a := range guard.Builtins() {
		for _, p := range a.Processes {
			if lower == strings.ToLower(p) || lower == strings.ToLower(lastPathPart(p)) {
				return fmt.Sprintf("拒绝终止 AI agent 进程 %s", name), ""
			}
		}
	}
	return "", name
}

func lastPathPart(s string) string {
	if i := strings.LastIndexAny(s, `/\`); i >= 0 {
		return s[i+1:]
	}
	return s
}
