package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// runMain 在受控 stdin/stdout 下运行 Main，返回退出码与 stdout 内容。
func runMain(t *testing.T, args ...string) (int, string) {
	t.Helper()
	var buf bytes.Buffer
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	code := Main(args)
	w.Close()
	os.Stdout = old
	if _, err := buf.ReadFrom(r); err != nil {
		t.Fatal(err)
	}
	return code, buf.String()
}

// fakeHomeWithCache 构造一个假 home，其中 ~/Library/Caches 下有一个超过阈值的缓存目录。
// generic.toml 中 Caches 根的 min_mb=150，小于阈值的条目会被跳过，因此这里用稀疏文件
// 把 blob 扩到 151MB（几乎不占磁盘）；同时让 CLI 测试不扫描真实用户目录（真实扫描需 10s+）。
func fakeHomeWithCache(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	cacheDir := filepath.Join(home, "Library", "Caches", "CliTestApp")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	blob := filepath.Join(cacheDir, "blob.bin")
	if err := os.WriteFile(blob, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(blob, 151<<20); err != nil {
		t.Fatal(err)
	}
	return home
}

// TestScanOutputsJSONOnly 验证 stdout 只有 JSON（AI-first 约定），
// 且候选中的 measure_only 项不可选。用 --home 指向假目录避免扫真实数据。
func TestScanOutputsJSONOnly(t *testing.T) {
	home := fakeHomeWithCache(t)
	code, out := runMain(t, "scan", "--home", home)
	if code != 0 {
		t.Fatalf("scan exit = %d, stdout: %s", code, out)
	}
	var doc scanOutput
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("stdout 不是合法 JSON: %v\n%s", err, out)
	}
	// 假 home 里的缓存应被发现。
	found := false
	for _, c := range doc.Candidates {
		if c.RuleID == "generic:Caches" {
			found = true
		}
		if !c.Selectable() && c.Selected {
			t.Errorf("候选 %s（risk=%s）不可选却被标记选中", c.RuleID, c.Risk)
		}
	}
	if !found {
		t.Errorf("generic:Caches 未出现在假 home 的扫描结果中: %s", out)
	}
}

// TestCleanRequiresIDs 验证缺 --ids 时报错且退出码非零。
func TestCleanRequiresIDs(t *testing.T) {
	code, out := runMain(t, "clean")
	if code == 0 {
		t.Errorf("clean 缺 --ids 应失败，stdout: %s", out)
	}
}

// TestCleanUnknownIDFailsClosed 验证未知 id 不执行任何删除并返回非零码。
// --home 指向假目录，避免扫描真实用户目录。
func TestCleanUnknownIDFailsClosed(t *testing.T) {
	home := fakeHomeWithCache(t)
	code, out := runMain(t, "clean", "--ids", "no-such-rule", "--home", home)
	if code == 0 {
		t.Errorf("未知 id 应失败，stdout: %s", out)
	}
}

// TestVersionAndSchema 验证 version 与 schema 输出。
func TestVersionAndSchema(t *testing.T) {
	code, out := runMain(t, "version")
	if code != 0 || !strings.Contains(out, "CachePal") {
		t.Errorf("version 输出异常: code=%d out=%s", code, out)
	}
	code, out = runMain(t, "schema")
	if code != 0 {
		t.Fatalf("schema exit = %d", code)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("schema 不是合法 JSON: %v", err)
	}
}

// TestUnknownCommand 验证未知命令返回 3。
func TestUnknownCommand(t *testing.T) {
	code, _ := runMain(t, "bogus")
	if code != 3 {
		t.Errorf("unknown command exit = %d, want 3", code)
	}
}
