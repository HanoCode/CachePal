package rule

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestBuiltinCacheReturnsIsolatedRegistry(t *testing.T) {
	first, err := LoadBuiltin()
	if err != nil {
		t.Fatal(err)
	}
	second, _ := LoadBuiltin()
	want := second.Rules[0].Name
	first.Rules[0].Name = "changed"
	if len(first.Rules[0].Paths) > 0 {
		first.Rules[0].Paths[0] = "changed"
	}
	first.Protected = append(first.Protected, "changed")
	third, _ := LoadBuiltin()
	if third.Rules[0].Name != want {
		t.Fatal("规则缓存被调用方修改")
	}
	if len(third.Rules[0].Paths) > 0 && third.Rules[0].Paths[0] == "changed" {
		t.Fatal("嵌套切片共享")
	}
	if len(third.Protected) != len(second.Protected) {
		t.Fatal("保护配置被污染")
	}
}

func TestFileCacheInvalidatesAndIsolates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rule.toml")
	write := func(name string) {
		t.Helper()
		// 完整合法字段：LoadFile 现在会在解析后执行 Validate，缺 risk/mode 的文件会被拒绝。
		raw := "version = 1\n[[rules]]\nid = 'test'\nname = '" + name + "'\nrisk = 'safe'\nmode = 'contents'\npaths = ['/tmp/test']\n"
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("first")
	first, err := LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	first.Rules[0].Paths[0] = "changed"
	second, _ := LoadFile(path)
	if second.Rules[0].Paths[0] != "/tmp/test" {
		t.Fatal("文件规则缓存未隔离")
	}
	write("other")
	stamp := time.Now().Add(time.Second)
	_ = os.Chtimes(path, stamp, stamp)
	third, err := LoadFile(path)
	if err != nil || third.Rules[0].Name != "other" {
		t.Fatalf("缓存未失效: %+v %v", third, err)
	}
	if err := os.WriteFile(path, []byte("invalid = ["), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadFile(path); err == nil {
		t.Fatal("损坏文件不能回退旧缓存")
	}
}

func BenchmarkLoadBuiltinUncached(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_, _ = loadBuiltin()
	}
}

func BenchmarkLoadBuiltinCached(b *testing.B) {
	_, _ = LoadBuiltin()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = LoadBuiltin()
	}
}
