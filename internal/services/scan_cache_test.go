package services

import (
	"os"
	"path/filepath"
	"testing"
)

// TestLastScanNormalizesSelectable 验证旧缓存中 measure_only 的 selectable=false
// 在恢复时按当前风险重算，而 protected 仍保持不可选。
func TestLastScanNormalizesSelectable(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	path := lastScanPath()
	if path == "" {
		t.Fatal("lastScanPath 为空")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	raw := `{"scannedAt":"2026-12-01T01:20:15","sources":[{"id":"s","name":"S","items":[
		{"id":"models","name":"models","risk":"measure_only","selectable":false},
		{"id":"secret","name":"secret","risk":"protected","selectable":false}
	]}]}`
	if err := os.WriteFile(path, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}

	got := (&TaskService{}).LastScan()
	if got.ScannedAt == "" {
		t.Fatal("LastScan 未读到缓存")
	}
	items := got.Sources[0].Items
	if !items[0].Selectable {
		t.Error("measure_only 应从旧缓存恢复为可选")
	}
	if items[1].Selectable {
		t.Error("protected 仍应不可选")
	}
}
