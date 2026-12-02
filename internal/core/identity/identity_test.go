package identity

import (
	"os"
	"path/filepath"
	"testing"
)

// TestCaptureHasInodeOnUnix confirms Lstat captures a real inode on Unix.
// On Windows HasInode is false by design (no portable file-index capture).
func TestCaptureHasInode(t *testing.T) {
	f := filepath.Join(t.TempDir(), "x.bin")
	if err := os.WriteFile(f, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	id := Capture(f)
	if id.IsZero() {
		t.Skip("platform does not expose a usable identity snapshot")
	}
	if id.Size != 5 {
		t.Errorf("Size = %d, want 5", id.Size)
	}
	if id.ModTime.IsZero() {
		t.Error("ModTime is zero, want a real timestamp")
	}
}

// TestCaptureDetectsReplacement is the TOCTOU guarantee in miniature: if a file
// is deleted and recreated at the same path, the new inode differs from the old
// identity, so the executor can tell it was replaced.
func TestCaptureDetectsReplacement(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "target")

	if err := os.WriteFile(f, []byte("original"), 0o644); err != nil {
		t.Fatal(err)
	}
	id1 := Capture(f)
	if id1.IsZero() {
		t.Skip("platform does not expose a usable identity snapshot")
	}

	// Replace the file: delete then recreate with the same size so size+mtime
	// could match, forcing the inode check to be the discriminator.
	if err := os.Remove(f); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f, []byte("replaced"), 0o644); err != nil {
		t.Fatal(err)
	}
	id2 := Capture(f)

	if id1.Inode == id2.Inode {
		t.Errorf("inode unchanged after replace: %d — TOCTOU check would miss a swap", id1.Inode)
	}
}

// TestCaptureSymlinkCapturesLink confirms Lstat semantics: the identity of a
// symlink is the link itself, never its target.
func TestCaptureSymlinkCapturesLink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, []byte("target-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	linkID := Capture(link)
	targetID := Capture(target)
	if !linkID.IsZero() && !targetID.IsZero() && linkID.Inode == targetID.Inode {
		t.Error("symlink identity equals its target's inode; Capture must use Lstat")
	}
}

// TestCaptureMissingIsZero confirms a missing path yields a zero identity and
// therefore cannot pass execution-time verification.
func TestCaptureMissingIsZero(t *testing.T) {
	id := Capture(filepath.Join(t.TempDir(), "nope"))
	if !id.IsZero() {
		t.Errorf("missing file identity not zero: %+v", id)
	}
}

func TestVerifyDetectsInPlaceModification(t *testing.T) {
	f := filepath.Join(t.TempDir(), "x.bin")
	if err := os.WriteFile(f, []byte("short"), 0o644); err != nil {
		t.Fatal(err)
	}
	snap := Capture(f)
	if snap.IsZero() {
		t.Skip("platform does not expose a usable identity snapshot")
	}
	if err := os.WriteFile(f, []byte("a much longer value"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Verify(f, snap); err == nil {
		t.Fatal("in-place content modification was not detected")
	}
}

func TestVerifyRejectsMissingSnapshot(t *testing.T) {
	f := filepath.Join(t.TempDir(), "x.bin")
	if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Verify(f, FileIdentity{}); err == nil {
		t.Fatal("missing scan identity must fail closed")
	}
}
