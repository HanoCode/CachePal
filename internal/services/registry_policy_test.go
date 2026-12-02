package services

import (
	"path/filepath"
	"testing"

	"github.com/HanoCode/CachePal/internal/core/rule"
)

func TestMergedRegistryProtectionReachesPolicy(t *testing.T) {
	root := t.TempDir()
	exact := filepath.Join(root, "exact")
	prefix := filepath.Join(root, "prefix")
	dst := &rule.Registry{Version: 1}
	src := &rule.Registry{
		Version:        1,
		Protected:      []string{exact},
		ProtectedPaths: []string{prefix},
	}
	mergeRegistry(dst, src)
	if len(dst.Protected) != 1 || len(dst.ProtectedPaths) != 1 {
		t.Fatalf("merged protection lost: protected=%v protectedPaths=%v", dst.Protected, dst.ProtectedPaths)
	}
	p := newPolicyForRegistry(dst, nil)
	if err := p.Check(exact); err == nil {
		t.Fatal("exact custom protected path was allowed")
	}
	if err := p.Check(filepath.Join(prefix, "child")); err == nil {
		t.Fatal("custom protected path prefix was allowed")
	}
}
