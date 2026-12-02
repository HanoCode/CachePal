//go:build !darwin && !windows && !linux

package trash

import (
	"context"
	"fmt"
)

// OtherTrash is a non-destructive fallback for platforms without a wired trash
// backend (e.g. Linux CI). It refuses to move anything, which makes the
// executor report "trash unavailable" and offer nothing rather than hard-delete
// — exactly the behaviour the engine guarantees.
//
// Tests that need a working backend supply their own fake implementing Trash.
type OtherTrash struct{}

// New returns the platform trash backend.
func New() Trash { return OtherTrash{} }

// Name identifies this backend in reports.
func (OtherTrash) Name() string { return "unavailable (no trash backend)" }

// Available is always false: this build has no trash support, so the executor
// must refuse to delete rather than fall back to hard delete.
func (OtherTrash) Available() bool { return false }

// Move is never reached because Available() is false.
func (OtherTrash) Move(ctx context.Context, paths []string) ([]Entry, error) {
	return nil, fmt.Errorf("no trash backend on this platform")
}
