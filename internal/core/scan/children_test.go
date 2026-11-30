package scan

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/HanoCode/CachePal/internal/core/safety"
)

// TestListChildrenReportsDirectChildrenWithSize 验证只列出直接子项，
// 文件大小准确，文件夹大小为其子树之和。
func TestListChildrenReportsDirectChildrenWithSize(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.bin"), make([]byte, 1000), 0o644); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(root, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "b.bin"), make([]byte, 500), 0o644); err != nil {
		t.Fatal(err)
	}

	policy := safety.NewPolicy(root, nil, nil, nil, false)
	kids, err := ListChildren(context.Background(), policy, root)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]Child{}
	for _, k := range kids {
		byName[k.Name] = k
	}

	a, ok := byName["a.bin"]
	if !ok || a.IsDir || a.SizeBytes != 1000 {
		t.Fatalf("a.bin 子项不正确: %+v (found=%v)", a, ok)
	}
	s, ok := byName["sub"]
	if !ok || !s.IsDir || s.SizeBytes != 500 {
		t.Fatalf("sub 子项不正确: %+v (found=%v)", s, ok)
	}
}
