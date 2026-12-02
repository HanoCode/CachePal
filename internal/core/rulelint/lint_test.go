package rulelint

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/HanoCode/CachePal/internal/core/rule"
)

// mkdirs 在 home 下创建若干目录。
func mkdirs(t *testing.T, home string, dirs ...string) {
	t.Helper()
	for _, d := range dirs {
		if err := os.MkdirAll(filepath.Join(home, filepath.FromSlash(d)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

func registry(rules ...rule.Rule) *rule.Registry {
	return &rule.Registry{Rules: rules}
}

func issuesByCode(res *Result, code string) []Issue {
	var out []Issue
	for _, i := range res.Issues {
		if i.Code == code {
			out = append(out, i)
		}
	}
	return out
}

func TestMissingPathWithSpecificAnchorIsRot(t *testing.T) {
	home := t.TempDir()
	mkdirs(t, home, ".claude")

	res := Run(registry(rule.Rule{
		ID: "claude-logs", Name: "Claude logs", Risk: rule.RiskConfirm,
		Impact: "logs", Paths: []string{"~/.claude/logs"},
	}), home, "darwin")

	gone := issuesByCode(res, "pathGone")
	if len(gone) != 1 {
		t.Fatalf("want 1 pathGone, got %d: %+v", len(gone), res.Issues)
	}
	if gone[0].Severity != SeverityWarn {
		t.Fatalf("severity = %q, want warn", gone[0].Severity)
	}
	if gone[0].Anchor != filepath.Join(home, ".claude") {
		t.Fatalf("anchor = %q, want the tool dir", gone[0].Anchor)
	}
	if res.WithoutTargets != 1 || res.WithTargets != 0 {
		t.Fatalf("counts = %+v", res)
	}
}

func TestMissingPathUnderGenericRootIsInfo(t *testing.T) {
	home := t.TempDir()
	mkdirs(t, home, ".cache")

	res := Run(registry(rule.Rule{
		ID: "chrome", Name: "Chrome", Risk: rule.RiskSafe,
		Impact: "cache", Paths: []string{"~/.cache/google-chrome"},
	}), home, "darwin")

	if got := issuesByCode(res, "pathGone"); len(got) != 0 {
		t.Fatalf("generic root must not be reported as rot: %+v", got)
	}
	missing := issuesByCode(res, "pathMissing")
	if len(missing) != 1 || missing[0].Severity != SeverityInfo {
		t.Fatalf("want one info pathMissing, got %+v", res.Issues)
	}
	if res.Counts[SeverityWarn] != 0 {
		t.Fatalf("no warnings expected, got %+v", res.Issues)
	}
}

func TestExistingPathCountsAsTarget(t *testing.T) {
	home := t.TempDir()
	mkdirs(t, home, ".tool/cache")

	res := Run(registry(rule.Rule{
		ID: "tool", Name: "Tool", Risk: rule.RiskSafe,
		Impact: "cache", Paths: []string{"~/.tool/cache"},
	}), home, "darwin")

	if res.WithTargets != 1 {
		t.Fatalf("WithTargets = %d, want 1", res.WithTargets)
	}
	if len(res.Issues) != 0 {
		t.Fatalf("clean rule should have no issues: %+v", res.Issues)
	}
}

// 一条规则常同时声明三个平台的路径；在 darwin 上不能把 Windows 路径判成失效。
func TestOtherPlatformPathsAreSkipped(t *testing.T) {
	home := t.TempDir()
	mkdirs(t, home, ".cache/chrome")

	res := Run(registry(rule.Rule{
		ID: "chrome", Name: "Chrome", Risk: rule.RiskSafe, Impact: "cache",
		Paths: []string{
			"~/.cache/chrome",
			`C:\Users\me\AppData\Local\Chrome\Cache`,
			"/var/cache/chromium",
		},
	}), home, "darwin")

	if len(res.Issues) != 0 {
		t.Fatalf("cross-platform paths must be ignored, got %+v", res.Issues)
	}
	if res.WithTargets != 1 {
		t.Fatalf("WithTargets = %d, want 1", res.WithTargets)
	}
}

func TestStructuralErrors(t *testing.T) {
	home := t.TempDir()

	res := Run(registry(
		rule.Rule{ID: "dup", Name: "Dup", Risk: rule.RiskSafe, Impact: "x", Paths: []string{"~/.cache/a"}},
		rule.Rule{ID: "dup", Name: "Dup again", Risk: rule.RiskSafe, Impact: "x", Paths: []string{"~/.cache/b"}},
		rule.Rule{ID: "empty", Name: "Empty", Risk: rule.RiskSafe, Impact: "x"},
		rule.Rule{ID: "excl", Name: "Exclude all", Risk: rule.RiskSafe, Impact: "x",
			Paths: []string{"~/.cache/c"}, Exclude: []string{"~/.cache/c"}},
	), home, "darwin")

	if got := issuesByCode(res, "duplicateId"); len(got) != 1 {
		t.Fatalf("want 1 duplicateId, got %d", len(got))
	}
	if got := issuesByCode(res, "noTarget"); len(got) != 1 {
		t.Fatalf("want 1 noTarget, got %d", len(got))
	}
	if got := issuesByCode(res, "excludeAll"); len(got) != 1 {
		t.Fatalf("want 1 excludeAll, got %d", len(got))
	}
	if res.Counts[SeverityError] < 3 {
		t.Fatalf("error count = %d, want >= 3", res.Counts[SeverityError])
	}
}

func TestOtherPlatformRuleIsInfo(t *testing.T) {
	res := Run(registry(rule.Rule{
		ID: "win-only", Name: "Win", Risk: rule.RiskSafe, Impact: "x",
		Platforms: []string{"windows"}, Paths: []string{`C:\Temp`},
	}), t.TempDir(), "darwin")

	if res.Applicable != 0 {
		t.Fatalf("Applicable = %d, want 0", res.Applicable)
	}
	if got := issuesByCode(res, "otherPlatform"); len(got) != 1 || got[0].Severity != SeverityInfo {
		t.Fatalf("want one info otherPlatform, got %+v", res.Issues)
	}
}

func TestGlobPrefixOnly(t *testing.T) {
	home := t.TempDir()
	mkdirs(t, home, ".claude/projects")

	res := Run(registry(rule.Rule{
		ID: "claude-jsonl", Name: "Claude sessions", Risk: rule.RiskSensitive,
		Impact: "history", Paths: []string{"~/.claude/projects/**/*.jsonl"},
	}), home, "darwin")

	// 目录存在、当前没有匹配文件：这是缓存被清空的正常状态，不应报问题。
	if len(res.Issues) != 0 {
		t.Fatalf("existing glob root must be alive with no issues, got %+v", res.Issues)
	}
	if res.WithTargets != 1 {
		t.Fatalf("WithTargets = %d, want 1", res.WithTargets)
	}
}

func TestMissingCommand(t *testing.T) {
	res := Run(registry(rule.Rule{
		ID: "cmd-only", Name: "Cmd", Risk: rule.RiskSafe, Impact: "x",
		Command: []string{"definitely-not-a-real-binary-xyz", "clean"},
	}), t.TempDir(), "darwin")

	got := issuesByCode(res, "missingCommand")
	if len(got) != 1 {
		t.Fatalf("want 1 missingCommand, got %+v", res.Issues)
	}
	// 命令型规则没有路径可退，缺命令即不可用。
	if got[0].Severity != SeverityError {
		t.Fatalf("severity = %q, want error for command-only rule", got[0].Severity)
	}
}

func TestStaticPrefix(t *testing.T) {
	cases := []struct{ in, prefix string }{
		{"/a/b/**/*.jsonl", "/a/b"},
		{"/a/b/c", "/a/b/c"},
		{"/a/*", "/a"},
	}
	for _, c := range cases {
		if got, _ := staticPrefix(c.in); got != c.prefix {
			t.Fatalf("staticPrefix(%q) = %q, want %q", c.in, got, c.prefix)
		}
	}
}
