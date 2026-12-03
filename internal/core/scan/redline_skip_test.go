package scan

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/HanoCode/CachePal/internal/core/rule"
	"github.com/HanoCode/CachePal/internal/core/safety"
)

// 用户目录红线排除必须进入 excluded 证据：否则规则结果恒空且 UI 无任何提示，
// 用户无从得知是安全策略而非「没有缓存」导致空结果。
func TestUserDirRedlineRecordedAsExcluded(t *testing.T) {
	home := t.TempDir()
	download := filepath.Join(home, "Downloads")
	if err := os.MkdirAll(download, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(download, "x.dmg"), make([]byte, 4096), 0o644); err != nil {
		t.Fatal(err)
	}

	reg := &rule.Registry{Version: 1, Rules: []rule.Rule{
		{ID: "installers", Name: "Installers", Risk: rule.RiskConfirm,
			Mode: rule.PathModeWhole, Kind: rule.KindDepCache, Impact: "test",
			Paths: []string{"~/Downloads/*.dmg"}},
	}}
	plan, err := New(reg, safety.NewDefaultPolicy(home), home).Scan(context.Background())
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if len(plan.Candidates) != 0 {
		t.Fatalf("红线下的安装镜像不应成为候选: %+v", plan.Candidates)
	}
	if plan.SkipCounts[SkipExcluded] == 0 {
		t.Fatalf("红线排除应计入 excluded 证据，得到 %+v", plan.SkipCounts)
	}
	found := false
	for _, sk := range plan.Skipped {
		if sk.Reason == SkipExcluded {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("excluded 证据列表为空: %+v", plan.Skipped)
	}
}
