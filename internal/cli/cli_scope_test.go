package cli

import (
	"reflect"
	"testing"
)

// TestResolveScopeFlagWins 命令行 --scope 显式指定时优先，逗号分隔并保留顺序。
func TestResolveScopeFlagWins(t *testing.T) {
	got := resolveScope("D:,/data/work")
	want := []string{"D:", "/data/work"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("resolveScope = %v, want %v", got, want)
	}
}

// TestSplitCSVDropsEmpty 空段被丢弃，避免 "D:,," 之类的输入产生空范围。
func TestSplitCSVDropsEmpty(t *testing.T) {
	got := splitCSV("D:,,")
	if !reflect.DeepEqual(got, []string{"D:"}) {
		t.Fatalf("splitCSV = %v", got)
	}
}
