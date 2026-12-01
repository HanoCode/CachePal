package services

import (
	"strings"
	"testing"
)

func TestRunElevatedGuideGates(t *testing.T) {
	ts := &TaskService{}

	if r := ts.RunElevatedGuide("sys-windows-winsxs", false); r.OK || !strings.Contains(r.Message, "二次确认") {
		t.Fatalf("unconfirmed call must be rejected: %+v", r)
	}
	if r := ts.RunElevatedGuide("does-not-exist", true); r.OK || !strings.Contains(r.Message, "规则不存在") {
		t.Fatalf("unknown rule must be rejected: %+v", r)
	}
	// 普通清理规则不是系统提权项，即使存在也不能走提权通道。
	if r := ts.RunElevatedGuide("npm-cache", true); r.OK || !strings.Contains(r.Message, "不允许提权") {
		t.Fatalf("non-system rule must be rejected: %+v", r)
	}
}
