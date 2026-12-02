package customcleanup

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Progress is an optional scan tick, throttled by the caller if needed.
type Progress struct {
	ScannedFiles int64
	ScannedBytes int64
	CurrentPath  string
}

// ProtectedCheck rejects a path when it must not be cleaned. The services
// layer injects the same safety policy used by every other cleanup tool.
type ProtectedCheck func(path string) error

// Scan walks the saved rules and returns the exact scope of files and empty
// directories that may be cleaned. Missing directories are skipped (counted)
// without mutating the saved rules; invalid or unsafe roots fail the scan.
func Scan(ctx context.Context, rules []Rule, protected ProtectedCheck, onProgress func(Progress)) (ScanResult, error) {
	result := ScanResult{
		Files:            []Entry{},
		EmptyDirectories: []string{},
	}
	missing := map[string]bool{}
	now := time.Now()

	for _, rule := range rules {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		matched := 0
		for _, raw := range rule.Roots {
			root := strings.TrimSpace(raw)
			if err := checkAncestors(root); err != nil {
				return result, err
			}
			info, err := os.Lstat(root)
			if errors.Is(err, os.ErrNotExist) {
				missing[filepath.Clean(root)] = true
				continue
			}
			if err != nil {
				return result, err
			}
			if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
				return result, errors.New("custom cleanup directories must be real directories")
			}
			rootDev := devOf(info)
			visited := map[string]bool{}
			err = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
				if ctxErr := ctx.Err(); ctxErr != nil {
					return ctxErr
				}
				if walkErr != nil {
					return nil
				}
				if d.IsDir() {
					if rule.SameFilesystem && path != root {
						if dirInfo, dirErr := d.Info(); dirErr == nil && devOf(dirInfo) != rootDev {
							return filepath.SkipDir
						}
					}
					if path != root && !rule.Recursive {
						return filepath.SkipDir
					}
					if d.Type()&os.ModeSymlink != 0 {
						return filepath.SkipDir
					}
					visited[filepath.Clean(path)] = false
					if onProgress != nil {
						onProgress(Progress{CurrentPath: path, ScannedFiles: result.ScannedFiles, ScannedBytes: result.ScannedBytes})
					}
					return nil
				}
				if d.Type()&os.ModeSymlink != 0 {
					return nil
				}
				info, err := d.Info()
				if err != nil || !info.Mode().IsRegular() {
					return nil
				}
				result.ScannedFiles++
				result.ScannedBytes += info.Size()
				if onProgress != nil {
					onProgress(Progress{CurrentPath: path, ScannedFiles: result.ScannedFiles, ScannedBytes: result.ScannedBytes})
				}
				if parent := filepath.Dir(path); visited[filepath.Clean(parent)] == false {
					visited[filepath.Clean(parent)] = true
				}
				if protected != nil {
					if err := protected(path); err != nil {
						return nil
					}
				}
				if !Matches(&rule, d.Name(), info.Size(), info.ModTime(), now) {
					return nil
				}
				if matched >= MaxEntriesPerRule {
					result.Truncated = true
					return nil
				}
				matched++
				result.Files = append(result.Files, Entry{
					Name:       d.Name(),
					Path:       path,
					ParentPath: filepath.Dir(path),
					Size:       info.Size(),
					Modified:   info.ModTime().UTC().Format(time.RFC3339),
					RuleID:     rule.ID,
					RuleName:   strings.TrimSpace(rule.Name),
				})
				return nil
			})
			if err != nil {
				return result, err
			}
			if rule.RemoveEmptyDirectories {
				for dir, hasFiles := range visited {
					if !hasFiles && dir != filepath.Clean(root) && isEmptyDir(dir) {
						result.EmptyDirectories = append(result.EmptyDirectories, dir)
					}
				}
			}
		}
	}
	result.MissingRoots = len(missing)
	sort.Slice(result.Files, func(i, j int) bool { return result.Files[i].Path < result.Files[j].Path })
	sort.Strings(result.EmptyDirectories)
	return result, nil
}

// checkAncestors inspects every component from the volume down so a missing
// child cannot conceal a link, a non-directory or an access failure above it.
func checkAncestors(root string) error {
	for ancestor := filepath.Clean(root); ; ancestor = filepath.Dir(ancestor) {
		if ancestor == "" || ancestor == "." {
			break
		}
		info, err := os.Lstat(ancestor)
		if err == nil {
			if info.Mode()&os.ModeSymlink != 0 {
				// macOS ships /var and /tmp as system aliases to /private.
				// They are trusted OS paths, not user-authored links.
				if isSystemPathAlias(ancestor) {
					if ancestor == filepath.Dir(ancestor) {
						break
					}
					continue
				}
				return errors.New("custom cleanup directories cannot contain links")
			}
			if !info.IsDir() {
				return errors.New("custom cleanup directories must be real directories")
			}
			if ancestor == filepath.Dir(ancestor) {
				break
			}
			continue
		}
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	return nil
}

func isSystemPathAlias(path string) bool {
	switch filepath.Clean(path) {
	case "/var", "/tmp", "/etc":
		return true
	default:
		return false
	}
}

func isEmptyDir(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	return len(entries) == 0
}
