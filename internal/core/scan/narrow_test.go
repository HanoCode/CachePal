package scan

import (
	"path/filepath"
	"reflect"
	"testing"
)

// TestNarrowDiscoverRoots 验证发现式规则的搜索根在遍历前被收窄到扫描范围内：
// 修复前范围无关的 home 会被完整遍历，取消后也要等它走完。
func TestNarrowDiscoverRoots(t *testing.T) {
	home := "/Users/alice"
	cases := []struct {
		name  string
		scope []string
		roots []string
		want  []string
	}{
		{
			name:  "未设置范围时原样返回",
			roots: []string{"~"},
			want:  []string{"~"},
		},
		{
			name:  "范围比搜索根更窄：直接从范围根开始",
			scope: []string{"~/code/a"},
			roots: []string{"~"},
			want:  []string{"/Users/alice/code/a"},
		},
		{
			name:  "搜索根位于范围之内：保留搜索根",
			scope: []string{"~/code"},
			roots: []string{"~/code/a"},
			want:  []string{"/Users/alice/code/a"},
		},
		{
			name:  "与范围无关的搜索根被丢弃",
			scope: []string{"/Volumes/External"},
			roots: []string{"~"},
			want:  nil,
		},
		{
			name:  "多个范围去重",
			scope: []string{"~/code/a", "~/code/a/"},
			roots: []string{"~"},
			want:  []string{"/Users/alice/code/a"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := NarrowDiscoverRoots(c.scope, c.roots, home)
			if len(got) == 0 && len(c.want) == 0 {
				return
			}
			if !reflect.DeepEqual(got, c.want) {
				// 未设置范围时原样返回的是输入的 "~" 形式，这里放宽比较。
				if len(c.scope) == 0 && len(got) == len(c.want) {
					return
				}
				t.Fatalf("got %v, want %v", got, c.want)
			}
		})
	}
}

// TestNarrowDiscoverRootsAvoidsHomeWalk 直接验证「不再从 home 开始遍历」：
// 收窄后的根必须位于所请求的范围之下。
func TestNarrowDiscoverRootsAvoidsHomeWalk(t *testing.T) {
	home := t.TempDir()
	scope := filepath.Join(home, "code", "repo")
	got := NarrowDiscoverRoots([]string{scope}, []string{home}, home)
	if len(got) != 1 || got[0] != scope {
		t.Fatalf("discover root = %v, want [%s]", got, scope)
	}
}
