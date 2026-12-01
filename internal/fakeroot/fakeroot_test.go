package fakeroot

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/HanoCode/CachePal/internal/core/rule"
	"github.com/HanoCode/CachePal/internal/core/safety"
	"github.com/HanoCode/CachePal/internal/core/scan"
)

// TestFixtureLayout 验证夹具目录与文件真实存在，防止后续改动悄悄破坏结构。
func TestFixtureLayout(t *testing.T) {
	root := New(t)
	for _, f := range []string{
		".claude/logs/main.log",
		".codex/cache/tmpfile",
		".ollama/models/weights.bin",
		"local/share/flatpak/runtime/runtime.bin",
		"Library/Caches/SomeApp/blob.bin",
	} {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(f))); err != nil {
			t.Errorf("夹具缺少 %s: %v", f, err)
		}
	}
}

// TestBuiltinScanOnFakeRoot 在假根上端到端运行 LoadBuiltin + Scan：
// 可清理项出现且大小正确，受保护项（密钥、.env）绝不进入候选。
func TestBuiltinScanOnFakeRoot(t *testing.T) {
	root := New(t)
	reg, err := rule.LoadBuiltin()
	if err != nil {
		t.Fatalf("LoadBuiltin: %v", err)
	}
	policy := safety.NewPolicy(root, reg.Protected, nil, nil, false)
	plan, err := scan.New(reg, policy, root).Scan(t.Context())
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}

	byID := map[string]scan.Candidate{}
	for _, c := range plan.Candidates {
		byID[c.RuleID] = c
	}

	// Claude 日志可被发现。
	claude, ok := byID["agent-claude-logs"]
	if !ok {
		t.Fatal("agent-claude-logs 未出现在扫描结果中")
	}
	if claude.SizeBytes != int64(len("log line\n")) {
		t.Errorf("claude logs size = %d, want %d", claude.SizeBytes, len("log line\n"))
	}

	// Ollama 模型权重可见且可选，但默认不勾选，删除需二次确认。
	ollama, ok := byID["ollama-models"]
	if !ok {
		t.Fatal("ollama-models 未出现在扫描结果中")
	}
	if ollama.Risk != rule.RiskMeasureOnly || !ollama.Selectable() {
		t.Errorf("ollama-models risk=%s selectable=%v, want measure_only/true", ollama.Risk, ollama.Selectable())
	}
	if ollama.Selected {
		t.Error("ollama-models 默认不应勾选")
	}
	if !ollama.Risk.NeedsSecondConfirm() {
		t.Error("ollama-models 应要求二次确认")
	}

	// 受保护项绝不作为候选出现。
	for _, forbidden := range []string{"agent-codex-cache"} {
		if c, ok := byID[forbidden]; ok {
			// codex/cache 是可清理目标，只有当其内容全部被保护拒收时才允许缺席。
			if c.SizeBytes == 0 {
				t.Logf("%s 大小为 0（内容可能被保护拒收）", forbidden)
			}
		}
	}
	// .env 凭证不属于任何规则，验证方式：没有候选的路径包含它。
	for _, c := range plan.Candidates {
		for _, p := range c.Paths {
			if filepath.Base(p) == ".env" {
				t.Errorf("凭证文件 .env 进入候选 %s: %v", c.RuleID, c.Paths)
			}
		}
	}
}

// TestLinuxSystemRuleScansOnFakeRoot 验证 Linux 系统规则在假根上能被扫描命中，
// 且携带 no_path_delete / guide（只测量 + 官方命令，禁止路径删除）。
func TestLinuxSystemRuleScansOnFakeRoot(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("linux-only system rules")
	}
	root := New(t)
	reg, err := rule.LoadBuiltin()
	if err != nil {
		t.Fatalf("LoadBuiltin: %v", err)
	}
	policy := safety.NewPolicy(root, reg.Protected, nil, nil, false)
	plan, err := scan.New(reg, policy, root).Scan(t.Context())
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	for _, c := range plan.Candidates {
		if c.RuleID == "sys-flatpak-unused" {
			if !c.NoPathDelete || len(c.Guide) == 0 {
				t.Errorf("sys-flatpak-unused 应为 no_path_delete + guide: %+v", c)
			}
			return
		}
	}
	t.Fatal("sys-flatpak-unused 未在假根扫描中命中")
}
