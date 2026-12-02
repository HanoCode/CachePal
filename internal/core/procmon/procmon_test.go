package procmon

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

const samplePS = `  101     1 Ss /usr/bin/launchd
  202   101 Z  (node)
  303   101 S  /usr/bin/node /Users/dev/app/server.js
`

const sampleLSOF = `COMMAND     PID USER   FD   TYPE             DEVICE SIZE/OFF NODE NAME
ControlCe   646  bws    9u  IPv4 0xa6ca2011b03b08d6      0t0  TCP *:7000 (LISTEN)
node        303  bws   20u  IPv4 0xa6ca2011b03b08d7      0t0  TCP 127.0.0.1:3000 (LISTEN)
vite        404  bws   18u  IPv6 0xa6ca2011b03b08d8      0t0  TCP [::1]:5173 (LISTEN)
`

func TestParseProcessesFindsZombieAndParent(t *testing.T) {
	procs := ParseProcesses([]byte(samplePS))
	if len(procs) != 3 {
		t.Fatalf("want 3 processes, got %d", len(procs))
	}
	zombies := ZombiesFrom(procs)
	if len(zombies) != 1 {
		t.Fatalf("want 1 zombie, got %d", len(zombies))
	}
	if zombies[0].PID != 202 || zombies[0].PPID != 101 {
		t.Fatalf("unexpected zombie identity: %+v", zombies[0])
	}
	if zombies[0].ParentName != "launchd" {
		t.Fatalf("parent name = %q, want launchd", zombies[0].ParentName)
	}
	if !strings.Contains(zombies[0].Note, "无法直接终止") {
		t.Fatalf("zombie note should say it cannot be killed: %q", zombies[0].Note)
	}
}

func TestParsePortsFiltersToAllowedPorts(t *testing.T) {
	owners := ParsePorts([]byte(sampleLSOF), DefaultPorts)
	if len(owners) != 2 {
		t.Fatalf("want 2 allowed port owners, got %d: %+v", len(owners), owners)
	}
	byPort := map[int]PortOwner{}
	for _, o := range owners {
		byPort[o.Port] = o
	}
	if byPort[3000].PID != 303 || byPort[5173].PID != 404 {
		t.Fatalf("unexpected port owners: %+v", byPort)
	}
}

func TestParsePortsNilAllowlistReturnsAll(t *testing.T) {
	owners := ParsePorts([]byte(sampleLSOF), nil)
	if len(owners) != 3 {
		t.Fatalf("nil allowlist should keep all ports, got %d: %+v", len(owners), owners)
	}
	found := map[int]bool{}
	for _, o := range owners {
		found[o.Port] = true
	}
	for _, port := range []int{3000, 5173, 7000} {
		if !found[port] {
			t.Errorf("port %d missing from full parse", port)
		}
	}
}

func TestParsePortsHandlesNetstat(t *testing.T) {
	out := `Proto  Local Address          Foreign Address        State           PID
TCP    0.0.0.0:8000            0.0.0.0:0              LISTENING       515
TCP    0.0.0.0:9000            0.0.0.0:0              LISTENING       616
`
	owners := ParsePorts([]byte(out), DefaultPorts)
	if len(owners) != 1 || owners[0].Port != 8000 || owners[0].PID != 515 {
		t.Fatalf("unexpected netstat owners: %+v", owners)
	}
}

func TestSnapshotToleratesCommandFailure(t *testing.T) {
	c := &Collector{
		Ports: DefaultPorts,
		Run: func(_ context.Context, name string, _ ...string) ([]byte, error) {
			if name == "ps" || name == "tasklist" {
				return []byte(samplePS), nil
			}
			return nil, errors.New("lsof unavailable")
		},
	}
	snap := c.Snapshot(context.Background())
	if len(snap.Zombies) != 1 {
		t.Fatalf("zombie list should survive port failure: %+v", snap)
	}
	if len(snap.Errors) != 1 || !strings.Contains(snap.Errors[0], "端口扫描失败") {
		t.Fatalf("want port failure recorded, got %+v", snap.Errors)
	}
	if snap.CheckedAt.IsZero() || time.Since(snap.CheckedAt) > time.Minute {
		t.Fatalf("unexpected CheckedAt: %v", snap.CheckedAt)
	}
}

func TestSnapshotEnrichesPortOwnerName(t *testing.T) {
	c := &Collector{
		Ports: DefaultPorts,
		Run: func(_ context.Context, name string, _ ...string) ([]byte, error) {
			if name == "ps" || name == "tasklist" {
				return []byte(samplePS), nil
			}
			return []byte(sampleLSOF), nil
		},
	}
	snap := c.Snapshot(context.Background())
	for _, o := range snap.Ports {
		if o.PID == 303 && o.Name != "node" {
			t.Fatalf("port owner name = %q, want node", o.Name)
		}
	}
}

func TestTerminateRejectsSystemPID(t *testing.T) {
	if err := New().Terminate(context.Background(), 1); err == nil {
		t.Fatal("PID 1 must be rejected")
	}
}
