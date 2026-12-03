package services

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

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

// CustomRuleCreateDTO 是新增自定义规则弹窗提交的基础字段。
// ID 由后端生成，高级安全字段保持零值，避免表单覆盖引擎默认策略。
type CustomRuleCreateDTO struct {
	Name     string   `json:"name"`
	Impact   string   `json:"impact"`
	Category string   `json:"category"`
	Risk     string   `json:"risk"`
	Mode     string   `json:"mode"`
	Paths    []string `json:"paths"`
}

const customRulesFileName = "custom.toml"

var customRuleFileMu sync.Mutex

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

func customRulesFilePath(st *Settings) string {
	if st == nil || strings.TrimSpace(st.CustomRulesDir) == "" {
		return ""
	}
	return filepath.Join(expandHomePath(strings.TrimSpace(st.CustomRulesDir)), customRulesFileName)
}

func newCustomRuleID() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return "custom-" + hex.EncodeToString(b[:]), nil
}

// appendCustomRule 读取固定文件、拒绝重复 ID、追加规则后原子写回。
// 文件损坏时直接报错，不覆盖用户已有内容。
func appendCustomRule(path string, ru rule.Rule) error {
	customRuleFileMu.Lock()
	defer customRuleFileMu.Unlock()

	reg := &rule.Registry{Version: 1}
	data, err := os.ReadFile(path)
	if err == nil {
		reg, err = rule.Load(data)
		if err != nil {
			return fmt.Errorf("解析自定义规则文件失败: %w", err)
		}
	} else if !os.IsNotExist(err) {
		return err
	}

	for _, existing := range reg.Rules {
		if existing.ID == ru.ID {
			return fmt.Errorf("规则 ID 已存在: %s", ru.ID)
		}
	}
	reg.Rules = append(reg.Rules, ru)
	if errs := reg.Validate(); len(errs) > 0 {
		return fmt.Errorf("规则校验失败: %s", errs[0].Error())
	}

	data, err = toml.Marshal(reg)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// CreateCustomRule 新增一条自定义规则，固定追加到自定义规则目录下的 custom.toml。
// 返回空串表示成功，否则为错误提示。
func (t *TaskService) CreateCustomRule(input CustomRuleCreateDTO) string {
	st := t.settings()
	path := customRulesFilePath(st)
	if path == "" {
		return "自定义规则目录为空"
	}

	input.Name = strings.TrimSpace(input.Name)
	input.Impact = strings.TrimSpace(input.Impact)
	input.Category = strings.TrimSpace(input.Category)
	input.Risk = strings.TrimSpace(input.Risk)
	input.Mode = strings.TrimSpace(input.Mode)
	if input.Name == "" {
		return "规则名称不能为空"
	}
	if input.Category == "" {
		return "规则分类不能为空"
	}
	if !validRuleRisk(input.Risk) {
		return "风险等级无效"
	}
	switch rule.PathMode(input.Mode) {
	case rule.PathModeContents, rule.PathModeWhole, rule.PathModeGlob:
	default:
		return "清理方式无效"
	}
	paths := make([]string, 0, len(input.Paths))
	for _, p := range input.Paths {
		if p = strings.TrimSpace(p); p != "" {
			paths = append(paths, p)
		}
	}
	if len(paths) == 0 {
		return "请至少填写一条路径"
	}

	id, err := newCustomRuleID()
	if err != nil {
		return err.Error()
	}
	ru := rule.Rule{
		ID:          id,
		Name:        input.Name,
		Risk:        rule.Risk(input.Risk),
		Regenerable: true,
		Kind:        rule.KindOther,
		Impact:      input.Impact,
		Category:    input.Category,
		Mode:        rule.PathMode(input.Mode),
		Paths:       paths,
	}
	if err := appendCustomRule(path, ru); err != nil {
		return err.Error()
	}
	return ""
}
