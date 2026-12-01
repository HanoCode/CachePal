package diskusage

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func writeRandom(t *testing.T, path string, n int) {
	t.Helper()
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i*31 + 7)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestIndependentDuplicates(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	writeRandom(t, a, 1<<20)
	writeRandom(t, b, 1<<20)
	groups, _ := FindDuplicates([]string{a, b}, 1)
	r := Annotate(groups)
	if len(r.Groups) != 1 {
		t.Fatalf("want 1 group, got %d", len(r.Groups))
	}
	g := r.Groups[0]
	if g.SharedHint != HintIndependent && g.SharedHint != HintUnknown {
		t.Fatalf("hint %s", g.SharedHint)
	}
	if g.ReclaimKeepOne <= 0 {
		t.Fatalf("independent copy must reclaim > 0")
	}
}

func TestHardLinkReclaimsNothing(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	writeRandom(t, a, 1<<20)
	if err := os.Link(a, b); err != nil {
		t.Skip("hard links unsupported")
	}
	r := Annotate(map[string][]string{"x": {a, b}})
	if r.Groups[0].ReclaimKeepOne != 0 {
		t.Fatalf("hard link must reclaim 0, got %d", r.Groups[0].ReclaimKeepOne)
	}
}

func TestSparseRatio(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("NTFS 需显式 FSCTL_SET_SPARSE")
	}
	p := filepath.Join(t.TempDir(), "sp")
	f, _ := os.Create(p)
	_ = f.Truncate(64 << 20)
	_, _ = f.WriteAt([]byte("x"), 64<<20)
	f.Close()
	u, err := Probe(p)
	if err != nil {
		t.Fatal(err)
	}
	if !u.Sparse || u.SparseRatio < 0.9 {
		t.Fatalf("want sparse, got %v", u)
	}
}

func TestAPFSCloneGroup(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("darwin only")
	}
	dir := t.TempDir()
	if v, _ := Volume(dir); !v.APFS {
		t.Skip("tmp is not APFS")
	}
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	writeRandom(t, a, 4<<20)
	if err := exec.Command("cp", "-c", a, b).Run(); err != nil {
		t.Skip("cp -c unavailable")
	}
	r := Annotate(map[string][]string{"x": {a, b}})
	g := r.Groups[0]
	if g.SharedHint != HintAllClones {
		t.Fatalf("want all_clones, got %s", g.SharedHint)
	}
	if g.Members[1].ReclaimIfDeletedAlone != 0 || !g.Members[1].ReclaimExact {
		t.Fatalf("clone delete alone should reclaim exactly 0: %+v", g.Members[1])
	}
}
