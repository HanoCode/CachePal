package clean

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/HanoCode/CachePal/internal/core/identity"
	"github.com/HanoCode/CachePal/internal/core/rule"
	"github.com/HanoCode/CachePal/internal/core/safety"
	"github.com/HanoCode/CachePal/internal/core/scan"
)

func TestContentsExecutionPreservesRootAndProtectedFiles(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, "cache")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	safe := filepath.Join(root, "ok.bin")
	secret := filepath.Join(root, "auth.json")
	for _, p := range []string{safe, secret} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	c := scan.Candidate{
		RuleID: "contents", Paths: []string{root}, ExecutePaths: []string{safe},
		PathMode: rule.PathModeContents, Risk: rule.RiskSafe,
		Identity: []identity.FileIdentity{identity.Capture(safe)},
	}
	ft := &fakeTrash{available: true}
	results := NewLocal(safety.NewPolicy(home, nil, nil, nil, false), ft).Execute(
		context.Background(), []scan.Candidate{c}, false, MethodTrash)
	if len(results) != 1 || results[0].Err != nil {
		t.Fatalf("execute: %+v", results)
	}
	if _, err := os.Stat(root); err != nil {
		t.Fatalf("root directory was removed: %v", err)
	}
	if _, err := os.Stat(secret); err != nil {
		t.Fatalf("protected file was removed: %v", err)
	}
	if _, err := os.Stat(safe); !os.IsNotExist(err) {
		t.Fatalf("safe target still exists: %v", err)
	}
	if !reflect.DeepEqual(ft.moved, []string{safe}) {
		t.Fatalf("moved = %v, want [%s]", ft.moved, safe)
	}
}

func TestDirectoryPreflightRejectsNewProtectedFile(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, "cache")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "ok.bin"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	c := newCandidate(t, root)
	// 模拟扫描后缓存目录中新建的凭证文件。
	if err := os.WriteFile(filepath.Join(root, "auth.json"), []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	ft := &fakeTrash{available: true}
	results := NewLocal(safety.NewPolicy(home, nil, nil, nil, false), ft).Execute(
		context.Background(), []scan.Candidate{c}, false, MethodTrash)
	if len(results) != 1 || results[0].Err == nil {
		t.Fatalf("new protected file should block directory deletion: %+v", results)
	}
	if len(ft.moved) != 0 {
		t.Fatalf("directory was moved despite protected child: %v", ft.moved)
	}
	if _, err := os.Stat(filepath.Join(root, "auth.json")); err != nil {
		t.Fatalf("protected child was removed: %v", err)
	}
}

type recordingCommandRunner struct {
	argv []string
	err  error
}

func (r *recordingCommandRunner) Run(_ context.Context, argv []string) ([]byte, error) {
	r.argv = append([]string(nil), argv...)
	return nil, r.err
}

func TestCommandRuleExecutesWithoutFallingBackToPathDelete(t *testing.T) {
	home := t.TempDir()
	target := filepath.Join(home, "cache")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(target, "keep.bin")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	c := scan.Candidate{
		RuleID: "command", Paths: []string{target}, ExecutePaths: []string{},
		Command: []string{"cleaner", "--flag"}, Risk: rule.RiskSafe,
	}
	runner := &recordingCommandRunner{}
	e := NewLocal(safety.NewPolicy(home, nil, nil, nil, false), &fakeTrash{available: true}).(*localExecutor)
	e.runner = runner
	results := e.Execute(context.Background(), []scan.Candidate{c}, false, MethodTrash)
	if len(results) != 1 || results[0].Err != nil {
		t.Fatalf("execute: %+v", results)
	}
	if results[0].Action != ActionCommand {
		t.Fatalf("action = %q, want command", results[0].Action)
	}
	if !reflect.DeepEqual(runner.argv, c.Command) {
		t.Fatalf("argv = %v, want %v", runner.argv, c.Command)
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatalf("command rule deleted measured path: %v", err)
	}

	runner.err = errors.New("boom")
	results = e.Execute(context.Background(), []scan.Candidate{c}, false, MethodTrash)
	if len(results) != 1 || results[0].Err == nil {
		t.Fatalf("command failure should be reported: %+v", results)
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatalf("failed command fell back to path deletion: %v", err)
	}
}
