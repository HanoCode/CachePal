package services

import (
	"strings"
	"testing"

	"github.com/HanoCode/CachePal/internal/core/procmon"
)

func diagSnapshot(name string) procmon.Snapshot {
	return procmon.Snapshot{
		Ports: []procmon.PortOwner{{Port: 3000, PID: 4242, Name: name}},
	}
}

func TestTerminationGuard(t *testing.T) {
	snap := diagSnapshot("node")

	cases := []struct {
		name    string
		confirm bool
		pid     int
		port    int
		self    int
		snap    procmon.Snapshot
		wantErr string
	}{
		{"未确认", false, 4242, 3000, 777, snap, "二次确认"},
		{"非白名单端口", true, 4242, 9000, 777, snap, "不在允许列表"},
		{"系统进程", true, 1, 3000, 777, snap, "拒绝终止系统进程"},
		{"自身进程", true, 777, 3000, 777, snap, "拒绝终止系统进程"},
		{"已释放端口", true, 9999, 3000, 777, snap, "已不再占用"},
		{"agent 进程", true, 4242, 3000, 777, diagSnapshot("claude"), "拒绝终止 AI agent 进程"},
		{"合法", true, 4242, 3000, 777, snap, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := terminationGuard(tc.confirm, tc.pid, tc.port, tc.self, tc.snap)
			if tc.wantErr == "" {
				if got != "" {
					t.Fatalf("want allow, got %q", got)
				}
				return
			}
			if !strings.Contains(got, tc.wantErr) {
				t.Fatalf("error = %q, want containing %q", got, tc.wantErr)
			}
		})
	}
}
