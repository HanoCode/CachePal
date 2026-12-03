package rule

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestMergeIntoRejectsRiskDowngrade 是本模块最重要的安全不变量：
// 同 ID 覆盖不得把风险降级，否则一条自定义 TOML 就能让 sensitive 的
// 会话历史被当成 safe 在无二次确认的情况下删除。
func TestMergeIntoRejectsRiskDowngrade(t *testing.T) {
	base := &Registry{Rules: []Rule{{ID: "codex-session", Risk: RiskSensitive}}}
	incoming := &Registry{Rules: []Rule{{ID: "codex-session", Risk: RiskSafe}}}

	warnings := MergeInto(base, incoming, MergeOptions{AllowOverride: true})
	if len(warnings) != 1 {
		t.Fatalf("downgrade should warn once, got %d", len(warnings))
	}
	if base.Rules[0].Risk != RiskSensitive {
		t.Fatalf("risk downgraded to %q", base.Rules[0].Risk)
	}
}

// TestMergeIntoAllowsEscalation 覆盖可以更保守（safe → confirm），这是用户
// 主动收紧时的合理诉求。
func TestMergeIntoAllowsEscalation(t *testing.T) {
	base := &Registry{Rules: []Rule{{ID: "npm-cache", Risk: RiskSafe}}}
	incoming := &Registry{Rules: []Rule{{ID: "npm-cache", Risk: RiskConfirm, Impact: "stricter"}}}

	if w := MergeInto(base, incoming, MergeOptions{AllowOverride: true}); len(w) != 0 {
		t.Fatalf("escalation should be allowed, got %v", w)
	}
	if base.Rules[0].Risk != RiskConfirm || base.Rules[0].Impact != "stricter" {
		t.Fatalf("escalation not applied: %+v", base.Rules[0])
	}
}

// TestMergeIntoKeepsNoPathDelete 覆盖不得取消系统级禁删约束。
func TestMergeIntoKeepsNoPathDelete(t *testing.T) {
	base := &Registry{Rules: []Rule{{ID: "winsxs", Risk: RiskMeasureOnly, NoPathDelete: true}}}
	incoming := &Registry{Rules: []Rule{{ID: "winsxs", Risk: RiskMeasureOnly, NoPathDelete: false}}}

	if w := MergeInto(base, incoming, MergeOptions{AllowOverride: true}); len(w) != 1 {
		t.Fatalf("expected a warning for dropping no_path_delete, got %v", w)
	}
	if !base.Rules[0].NoPathDelete {
		t.Fatal("no_path_delete constraint was removed by an override")
	}
}

// TestMergeIntoWithoutOverrideKeepsBuiltin 关闭覆盖开关时保持既有语义：
// 内置优先，同 ID 的降级与升级都不生效。
func TestMergeIntoWithoutOverrideKeepsBuiltin(t *testing.T) {
	base := &Registry{Rules: []Rule{{ID: "x", Risk: RiskSafe}}}
	incoming := &Registry{Rules: []Rule{{ID: "x", Risk: RiskConfirm}}}
	if w := MergeInto(base, incoming, MergeOptions{}); len(w) != 0 {
		t.Fatalf("no override → no warnings, got %v", w)
	}
	if base.Rules[0].Risk != RiskSafe {
		t.Fatalf("builtin replaced without override: %q", base.Rules[0].Risk)
	}
}

// TestMergeIntoAppendsNewRules 新规则照常加入，保护路径始终合并。
func TestMergeIntoAppendsNewRules(t *testing.T) {
	base := &Registry{Rules: []Rule{{ID: "a", Risk: RiskSafe}}, Protected: []string{"/a"}}
	incoming := &Registry{
		Rules:     []Rule{{ID: "b", Risk: RiskSafe}},
		Protected: []string{"/b"},
	}
	MergeInto(base, incoming, MergeOptions{AllowOverride: true})
	if len(base.Rules) != 2 || base.Rules[1].ID != "b" {
		t.Fatalf("new rule not appended: %+v", base.Rules)
	}
	if len(base.Protected) != 2 {
		t.Fatalf("protected paths not merged: %+v", base.Protected)
	}
}

// TestLoadFileRejectsInvalidRegistry 结构不合法的自定义规则必须被拒绝，
// 而不是静默合并进删除闸门。
func TestLoadFileRejectsInvalidRegistry(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]string{
		// measure_only 不允许携带 command：修复前 LoadFile 不校验，此文件会被合并。
		"measure-with-command.toml": "version = 1\n[[rules]]\nid = 'm'\nname = 'M'\nrisk = 'measure_only'\nmode = 'contents'\npaths = ['/tmp/m']\ncommand = ['rm', '-rf']\n",
		// no_path_delete 必须是 measure_only + guide。
		"bad-nopathdelete.toml": "version = 1\n[[rules]]\nid = 'n'\nname = 'N'\nrisk = 'safe'\nmode = 'contents'\npaths = ['/tmp/n']\nno_path_delete = true\n",
		// 缺少 risk 的规则结构上不可判定，必须拒绝。
		"no-risk.toml": "version = 1\n[[rules]]\nid = 'r'\nname = 'R'\nmode = 'contents'\npaths = ['/tmp/r']\n",
	}
	for name, body := range cases {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadFile(path); err == nil {
			t.Fatalf("%s: expected validation error, got nil", name)
		}
	}
}

// TestLoadFileDefaultsModeForLegacyRules 历史规则省略 mode 时按 contents 处理，
// 语义与历史清理行为一致（清空内容、保留目录）。
func TestLoadFileDefaultsModeForLegacyRules(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.toml")
	body := "[[rules]]\nid = 'legacy'\nname = 'L'\nrisk = 'safe'\npaths = ['/tmp/legacy']\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	reg, err := LoadFile(path)
	if err != nil {
		t.Fatalf("legacy rule should still load: %v", err)
	}
	if reg.Rules[0].Mode != PathModeContents {
		t.Fatalf("mode = %q, want contents", reg.Rules[0].Mode)
	}
	if reg.Version != 1 {
		t.Fatalf("version = %d, want 1", reg.Version)
	}
	if _, err := Load([]byte(body)); err != nil {
		t.Fatalf("raw Load must stay permissive: %v", err)
	}
}

// TestRiskRankOrdering 固定风险秩的顺序，避免后续新增等级时悄悄打乱比较。
func TestRiskRankOrdering(t *testing.T) {
	order := []Risk{RiskSafe, RiskUnknown, RiskConfirm, RiskMeasureOnly, RiskRegret, RiskSensitive, RiskProtected}
	for i := 1; i < len(order); i++ {
		if order[i].Rank() <= order[i-1].Rank() {
			t.Fatalf("%q should rank above %q", order[i], order[i-1])
		}
	}
	if !RiskSafe.weakerThan(RiskSensitive) {
		t.Fatal("safe should be weaker than sensitive")
	}
	if RiskSensitive.weakerThan(RiskSafe) {
		t.Fatal("sensitive should not be weaker than safe")
	}
	if !strings.Contains((MergeWarning{RuleID: "x", Msg: "m"}).Error(), "m") {
		t.Fatal("MergeWarning.Error should expose its message")
	}
}
