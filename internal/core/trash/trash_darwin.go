//go:build darwin

package trash

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// DarwinTrash moves items to ~/.Trash directly (no Finder/AppleScript, which
// times out when headless).
type DarwinTrash struct{}

// New returns the platform trash backend.
func New() Trash { return DarwinTrash{} }

// Name identifies this backend in reports.
func (DarwinTrash) Name() string { return "macOS Trash" }

// Available reports whether ~/.Trash exists and is a directory.
func (DarwinTrash) Available() bool {
	_, err := trashDir()
	return err == nil
}

// Move sends each path to the trash. A path that cannot be moved is recorded
// as an error and does not abort the others.
func (DarwinTrash) Move(ctx context.Context, paths []string) ([]Entry, error) {
	dir, err := trashDir()
	if err != nil {
		return nil, err
	}
	var moved []Entry
	var firstErr error
	for _, p := range paths {
		if ctx.Err() != nil {
			return moved, ctx.Err()
		}
		dst, err := moveTo(dir, p)
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("move %q: %w", p, err)
			}
			continue
		}
		var sz int64
		if fi, statErr := os.Stat(dst); statErr == nil && !fi.IsDir() {
			sz = fi.Size()
		}
		moved = append(moved, Entry{
			OriginalPath: p,
			TrashedName:  dst,
			Size:         sz,
			MovedAt:      time.Now().UTC().Format(time.RFC3339),
		})
	}
	return moved, firstErr
}

func trashDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(home, ".Trash")
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return "", fmt.Errorf("trash dir unavailable: %w", err)
	}
	return dir, nil
}

// moveTo renames src into dir, uniquifying the basename on conflict so a
// same-named item already in the trash is never overwritten.
func moveTo(dir, src string) (string, error) {
	base := filepath.Base(src)
	dst := filepath.Join(dir, base)
	if _, err := os.Lstat(dst); err == nil {
		dst = filepath.Join(dir, fmt.Sprintf("%s.%d", base, time.Now().UnixNano()))
	}
	return dst, os.Rename(src, dst)
}
