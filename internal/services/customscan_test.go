package services

import (
	"testing"

	"github.com/HanoCode/CachePal/internal/core/customcleanup"
	"github.com/HanoCode/CachePal/internal/core/scan"
)

// 跨规则全局去重：同一文件被两条规则命中时只保留第一条，
// 可回收量与清单都不重复计入。
func TestMergeCustomSourcesDeduplicatesAcrossRules(t *testing.T) {
	size := int64(1 << 20)
	summary := SummaryDTO{}
	rules := []customcleanup.Rule{
		{ID: "r1", Name: "规则一"},
		{ID: "r2", Name: "规则二"},
	}
	files := []customcleanup.Entry{
		{RuleID: "r1", Name: "same.bin", Path: "/tmp/same.bin", Size: size},
		{RuleID: "r2", Name: "same.bin", Path: "/tmp/same.bin", Size: size},
		{RuleID: "r2", Name: "other.bin", Path: "/tmp/other.bin", Size: size},
	}
	refs := map[string]scan.Candidate{}
	mergeCustomSources(&summary, rules, files, refs)

	if summary.ReclaimableBytes != size*2 {
		t.Fatalf("跨规则重复路径应只计一次，ReclaimableBytes=%d", summary.ReclaimableBytes)
	}
	total := 0
	for _, src := range summary.Sources {
		total += len(src.Items)
	}
	if total != 2 {
		t.Fatalf("去重后应共 2 条，实际 %d", total)
	}
	if len(refs) != 2 {
		t.Fatalf("清理引用应 2 条，实际 %d", len(refs))
	}
}
