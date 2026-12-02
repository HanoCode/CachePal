package services

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/HanoCode/CachePal/internal/core/rule"
)

// RuleEditDTO 是规则商店抽屉里可编辑的常用字段。
// 其他高级字段从原内置规则继承，避免表单覆盖安全相关配置。
type RuleEditDTO struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Impact   string   `json:"impact"`
	Category string   `json:"category"`
	Risk     string   `json:"risk"`
	Paths    []string `json:"paths"`
}

// ruleOverridePath 用 ID 的哈希命名覆盖文件，避免规则 ID 中的 ":" 等字符
// 在 Windows 上成为非法文件名，同时保证同一 ID 总能定位到同一文件。
func ruleOverridePath(dir, id string) string {
	dir = expandHomePath(strings.TrimSpace(dir))
	if dir == "" || strings.TrimSpace(id) == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(id))
	return filepath.Join(dir, "override-"+hex.EncodeToString(sum[:6])+".toml")
}

func hasRuleOverride(st *Settings, id string) bool {
	if st == nil || st.CustomRulesDir == "" {
		return false
	}
	path := ruleOverridePath(st.CustomRulesDir, id)
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func findBuiltinRule(id string) (*rule.Rule, bool) {
	reg, err := rule.LoadBuiltin()
	if err != nil {
		return nil, false
	}
	for i := range reg.Rules {
		if reg.Rules[i].ID == id {
			return &reg.Rules[i], true
		}
	}
	return nil, false
}

func validRuleRisk(s string) bool {
	switch rule.Risk(s) {
	case rule.RiskProtected, rule.RiskSensitive, rule.RiskRegret, rule.RiskConfirm,
		rule.RiskSafe, rule.RiskUnknown, rule.RiskMeasureOnly:
		return true
	default:
		return false
	}
}

// SaveBuiltinRuleEdit 把内置规则的编辑结果写入自定义规则目录作为同 ID 覆盖。
// 开关关闭时拒绝写入，避免用户在不知情的情况下改变扫描行为。返回空串表示成功。
func (t *TaskService) SaveBuiltinRuleEdit(edit RuleEditDTO) string {
	st := t.settings()
	if st == nil || !st.AllowBuiltinRuleEdit {
		return "请先在设置中开启「允许修改内置规则」"
	}
	edit.ID = strings.TrimSpace(edit.ID)
	original, ok := findBuiltinRule(edit.ID)
	if !ok {
		return "只能修改内置规则"
	}
	edit.Name = strings.TrimSpace(edit.Name)
	edit.Category = strings.TrimSpace(edit.Category)
	edit.Risk = strings.TrimSpace(edit.Risk)
	if edit.Name == "" {
		return "规则名称不能为空"
	}
	if edit.Category == "" {
		return "规则分类不能为空"
	}
	if !validRuleRisk(edit.Risk) {
		return "风险等级无效"
	}
	paths := make([]string, 0, len(edit.Paths))
	for _, p := range edit.Paths {
		if p = strings.TrimSpace(p); p != "" {
			paths = append(paths, p)
		}
	}

	updated := *original
	updated.Name = edit.Name
	updated.Impact = strings.TrimSpace(edit.Impact)
	updated.Category = edit.Category
	updated.Risk = rule.Risk(edit.Risk)
	updated.Paths = paths

	data, err := toml.Marshal(struct {
		Version int         `toml:"version"`
		Rules   []rule.Rule `toml:"rules"`
	}{Version: 1, Rules: []rule.Rule{updated}})
	if err != nil {
		return err.Error()
	}
	path := ruleOverridePath(st.CustomRulesDir, edit.ID)
	if path == "" {
		return "自定义规则目录为空"
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err.Error()
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err.Error()
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err.Error()
	}
	return ""
}

// ResetBuiltinRuleEdit 删除内置规则的本地覆盖文件，恢复内置原样。
// 关闭开关时仍允许重置，避免用户遗留无法清理的覆盖文件。
func (t *TaskService) ResetBuiltinRuleEdit(id string) string {
	st := t.settings()
	if st == nil || st.CustomRulesDir == "" {
		return ""
	}
	path := ruleOverridePath(st.CustomRulesDir, id)
	if path == "" {
		return ""
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err.Error()
	}
	return ""
}
