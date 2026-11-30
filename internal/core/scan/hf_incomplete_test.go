package scan

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/HanoCode/CachePal/internal/core/rule"
	"github.com/HanoCode/CachePal/internal/core/safety"
)

// TestHFIncompleteGlobExpandsToResidue glob 规则在扫描时展开为真实的 .incomplete 文件，已完成的 blob 不计入。
func TestHFIncompleteGlobExpandsToResidue(t *testing.T) {
	home := t.TempDir()
	blobs := filepath.Join(home, ".cache", "huggingface", "hub", "models--x--y", "blobs")
	writeScopeFixture(t, filepath.Join(blobs, "abc.incomplete"), 4096)
	writeScopeFixture(t, filepath.Join(blobs, "done"), 4096)

	reg := &rule.Registry{Version: 1, Rules: []rule.Rule{{
		ID: "hf-incomplete", Name: "hf", Risk: rule.RiskConfirm, Mode: rule.PathModeGlob,
		Kind: rule.KindDepCache, Regenerable: true, Impact: "test",
		Paths: []string{"~/.cache/huggingface/hub/models--*/blobs/*.incomplete"},
	}}}
	policy := safety.NewPolicy(home, nil, nil, nil, false)

	plan, err := New(reg, policy, home).Scan(context.Background())
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if len(plan.Candidates) != 1 {
		t.Fatalf("候选数量 = %d，want 1", len(plan.Candidates))
	}
	c := plan.Candidates[0]
	want := filepath.Join(blobs, "abc.incomplete")
	if len(c.Paths) != 1 || c.Paths[0] != want {
		t.Fatalf("路径 = %v，want [%s]", c.Paths, want)
	}
	if c.SizeBytes < 4096 {
		t.Errorf("size = %d, want >= 4096", c.SizeBytes)
	}
}
