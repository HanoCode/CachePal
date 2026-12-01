package services

import (
	"github.com/HanoCode/CachePal/internal/core/elevate"
	"github.com/HanoCode/CachePal/internal/core/rule"
)

// ElevatedGuideResultDTO 是一次提权执行的结构化结果。
type ElevatedGuideResultDTO struct {
	OK      bool   `json:"ok"`
	Message string `json:"message"`
	Output  string `json:"output"`
}

// RunElevatedGuide 执行某条系统规则的官方 guide 命令。
//
// 前端只传 ruleID——命令 argv 永远从规则库取回，绝不接收外部命令字符串。
// 只有 measure_only + no_path_delete 且带 guide 的规则可被提权执行；
// 不经过路径删除通道，policy/clean 的 no_path_delete 双闸门仍然生效。
// 必须显式二次确认（confirm=true）。
func (t *TaskService) RunElevatedGuide(ruleID string, confirm bool) ElevatedGuideResultDTO {
	if !confirm {
		return ElevatedGuideResultDTO{Message: "需要用户二次确认后才能提权执行"}
	}
	reg, err := t.loadRegistry()
	if err != nil {
		return ElevatedGuideResultDTO{Message: "规则库加载失败: " + err.Error()}
	}
	r := reg.FindRule(ruleID)
	if r == nil {
		return ElevatedGuideResultDTO{Message: "规则不存在: " + ruleID}
	}
	if r.Risk != rule.RiskMeasureOnly || !r.NoPathDelete || len(r.Guide) == 0 {
		return ElevatedGuideResultDTO{Message: "该规则不允许提权执行"}
	}
	if err := elevate.Validate(r.Guide); err != nil {
		return ElevatedGuideResultDTO{Message: err.Error()}
	}
	res := elevate.Run(t.ctx, r.Guide)
	if !res.OK {
		return ElevatedGuideResultDTO{Message: res.Error}
	}
	return ElevatedGuideResultDTO{OK: true, Message: "命令已执行", Output: res.Output}
}
