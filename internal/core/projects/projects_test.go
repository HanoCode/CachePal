package projects

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HanoCode/CachePal/internal/core/clean"
	"github.com/HanoCode/CachePal/internal/core/gitstate"
	"github.com/HanoCode/CachePal/internal/core/rule"
	"github.com/HanoCode/CachePal/internal/core/scan"
)

func TestVerdict(t *testing.T) {
	cases := []struct {
		name    string
		state   gitstate.State
		verdict string
	}{
		{"git unavailable", gitstate.State{IdleDays: -1, Err: "git not found"}, "blocked"},
		{"not a repo", gitstate.State{IsRepo: false, IdleDays: -1}, "review"},
		{"dirty", gitstate.State{IsRepo: true, Dirty: true, DirtyFiles: 2, IdleDays: 10}, "review"},
		{"unpushed", gitstate.State{IsRepo: true, Ahead: 3, IdleDays: 10}, "review"},
		{"active", gitstate.State{IsRepo: true, IdleDays: 1}, "review"},
		{"idle clean", gitstate.State{IsRepo: true, IdleDays: 30}, "clean"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			verdict, reason := Verdict(c.state)
			if verdict != c.verdict {
				t.Fatalf("verdict = %q, want %q (reason %q)", verdict, c.verdict, reason)
			}
			if reason == "" {
				t.Fatal("verdict must always carry a reason")
			}
		})
	}
}

func TestProjectRootHandlesNestedSubdir(t *testing.T) {
	got := projectRoot("/work/app/.next/cache", ".next/cache")
	if got != "/work/app" {
		t.Fatalf("projectRoot = %q, want /work/app", got)
	}
	// 子目录不匹配时原样返回，避免把父目录误当项目根。
	if got := projectRoot("/work/app/other", ".next/cache"); got != "/work/app/other" {
		t.Fatalf("projectRoot = %q, want unchanged", got)
	}
}

func TestExpandHome(t *testing.T) {
	if got := expandHome("~/code", "/home/u"); got != filepath.Join("/home/u", "code") {
		t.Fatalf("expandHome = %q", got)
	}
	if got := expandHome("/abs", "/home/u"); got != "/abs" {
		t.Fatalf("absolute path must be unchanged, got %q", got)
	}
}

// fixture 在 tmp/code/<name> 下建一个 Next.js 项目，缓存目录写一个 2MB 文件。
func fixture(t *testing.T, name string) (projectDir, cacheDir string) {
	t.Helper()
	base := t.TempDir()
	projectDir = filepath.Join(base, "code", name)
	cacheDir = filepath.Join(projectDir, ".next", "cache")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projectDir, "package.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	blob := filepath.Join(cacheDir, "chunk.bin")
	if err := os.WriteFile(blob, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(blob, 2<<20); err != nil {
		t.Fatal(err)
	}
	return projectDir, cacheDir
}

func gitInit(t *testing.T, dir string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	for _, args := range [][]string{
		{"init", "-q"},
		{"config", "user.email", "test@example.com"},
		{"config", "user.name", "Test"},
		{"add", "-A"},
		{"commit", "-q", "-m", "init"},
	} {
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
}

func TestDiscoverGroupsByProject(t *testing.T) {
	projectDir, cacheDir := fixture(t, "app")
	gitInit(t, projectDir)

	reg, err := rule.LoadBuiltin()
	if err != nil {
		t.Fatal(err)
	}
	rep := Discover(context.Background(), reg, []string{filepath.Dir(filepath.Dir(projectDir))}, 1)
	if len(rep.Projects) != 1 {
		t.Fatalf("projects = %d, want 1: %+v", len(rep.Projects), rep.Projects)
	}
	p := rep.Projects[0]
	if p.Root != projectDir {
		t.Fatalf("root = %q, want %q (nested subdir must not leak into the root)", p.Root, projectDir)
	}
	if len(p.Caches) != 1 || p.Caches[0].Path != cacheDir {
		t.Fatalf("caches = %+v, want the .next/cache dir", p.Caches)
	}
	if p.Caches[0].RuleID != "proj-next-cache" {
		t.Fatalf("ruleId = %q, want proj-next-cache", p.Caches[0].RuleID)
	}
	if p.TotalBytes < 2<<20 {
		t.Fatalf("totalBytes = %d, want >= 2MB", p.TotalBytes)
	}
	if !p.Git.IsRepo {
		t.Fatalf("git state not read: %+v", p.Git)
	}
	if p.Verdict != "clean" && p.Verdict != "review" {
		t.Fatalf("verdict = %q", p.Verdict)
	}
	if rep.TotalBytes != p.TotalBytes {
		t.Fatalf("report total = %d, project total = %d", rep.TotalBytes, p.TotalBytes)
	}
}

func TestDiscoverMarksDirtyRepoForReview(t *testing.T) {
	projectDir, _ := fixture(t, "app")
	gitInit(t, projectDir)
	if err := os.WriteFile(filepath.Join(projectDir, "package.json"), []byte(`{"x":1}`), 0o644); err != nil {
		t.Fatal(err)
	}

	reg, err := rule.LoadBuiltin()
	if err != nil {
		t.Fatal(err)
	}
	rep := Discover(context.Background(), reg, []string{filepath.Dir(filepath.Dir(projectDir))}, 1)
	if len(rep.Projects) != 1 {
		t.Fatalf("projects = %d, want 1", len(rep.Projects))
	}
	if rep.Projects[0].Verdict != "review" {
		t.Fatalf("verdict = %q, want review for a dirty repo", rep.Projects[0].Verdict)
	}
	if !strings.Contains(rep.Projects[0].Reason, "modified") {
		t.Fatalf("reason = %q, want it to mention modified files", rep.Projects[0].Reason)
	}
	if rep.SafeBytes != 0 {
		t.Fatalf("safeBytes = %d, want 0 when nothing is clean", rep.SafeBytes)
	}
}

func TestDiscoverRespectsMinSize(t *testing.T) {
	projectDir, _ := fixture(t, "app")

	reg, err := rule.LoadBuiltin()
	if err != nil {
		t.Fatal(err)
	}
	rep := Discover(context.Background(), reg, []string{filepath.Dir(filepath.Dir(projectDir))}, 100)
	if len(rep.Projects) != 0 {
		t.Fatalf("projects = %d, want 0 below the size threshold", len(rep.Projects))
	}
	if rep.Note == "" {
		t.Fatal("empty report must explain why it is empty")
	}
}

// recordingExecutor 记录执行参数，不碰真实文件。
type recordingExecutor struct {
	cands []scan.Candidate
	dry   bool
}

func (e *recordingExecutor) Execute(_ context.Context, cands []scan.Candidate, dry bool, _ clean.Method) []clean.Result {
	e.cands = cands
	e.dry = dry
	out := make([]clean.Result, 0, len(cands))
	for _, c := range cands {
		out = append(out, clean.Result{RuleID: c.RuleID, Paths: c.Paths, FreedBytes: c.SizeBytes})
	}
	return out
}

func (e *recordingExecutor) Undo(_ []clean.Result) *clean.UndoReport { return nil }

func TestPurgeFiltersByVerdict(t *testing.T) {
	reg := &rule.Registry{Rules: []rule.Rule{{
		ID: "proj-next-cache", Name: "Next cache", Risk: rule.RiskConfirm,
		Category: "devenv", Regenerable: true, Impact: "rebuilds",
	}}}
	rep := &Report{Projects: []Project{
		{Root: "/a", Name: "a", Verdict: "clean",
			Caches: []Cache{{RuleID: "proj-next-cache", Path: "/a/.next/cache", SizeBytes: 100}}},
		{Root: "/b", Name: "b", Verdict: "review", Reason: "dirty",
			Caches: []Cache{{RuleID: "proj-next-cache", Path: "/b/.next/cache", SizeBytes: 200}}},
		{Root: "/c", Name: "c", Verdict: "blocked", Reason: "git unavailable",
			Caches: []Cache{{RuleID: "proj-next-cache", Path: "/c/.next/cache", SizeBytes: 300}}},
	}}

	exec := &recordingExecutor{}
	out := Purge(context.Background(), reg, exec, rep, nil, false, true)

	if len(exec.cands) != 1 || exec.cands[0].Paths[0] != "/a/.next/cache" {
		t.Fatalf("only clean project may pass, got %+v", exec.cands)
	}
	if !exec.dry {
		t.Fatal("dry flag must reach the executor")
	}
	if len(out.Skipped) != 2 {
		t.Fatalf("skipped = %d, want 2 (review + blocked)", len(out.Skipped))
	}
	if len(out.Items) != 1 || out.Items[0].RuleID != "proj-next-cache" {
		t.Fatalf("items = %+v", out.Items)
	}
	// 执行器拿到的候选必须有身份快照，否则 TOCTOU 复检无从进行。
	if len(exec.cands[0].Identity) != 1 {
		t.Fatal("candidate must carry an identity snapshot")
	}
}

func TestPurgeIncludeReviewAndOnly(t *testing.T) {
	reg := &rule.Registry{Rules: []rule.Rule{{
		ID: "r", Name: "Rule", Risk: rule.RiskConfirm, Regenerable: true, Impact: "x",
	}}}
	rep := &Report{Projects: []Project{
		{Root: "/a", Verdict: "clean", Caches: []Cache{{RuleID: "r", Path: "/a/cache", SizeBytes: 10}}},
		{Root: "/b", Verdict: "review", Caches: []Cache{{RuleID: "r", Path: "/b/cache", SizeBytes: 20}}},
	}}

	exec := &recordingExecutor{}
	Purge(context.Background(), reg, exec, rep, map[string]bool{"/b": true}, true, false)
	if len(exec.cands) != 1 || exec.cands[0].Paths[0] != "/b/cache" {
		t.Fatalf("only=/b with includeReview must pick /b, got %+v", exec.cands)
	}

	exec = &recordingExecutor{}
	Purge(context.Background(), reg, exec, rep, nil, true, false)
	if len(exec.cands) != 2 {
		t.Fatalf("includeReview must pick both, got %d", len(exec.cands))
	}
}
