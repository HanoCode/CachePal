package extras

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Residue is one candidate leftover directory from an uninstalled app.
type Residue struct {
	Path   string `json:"path"`
	Bundle string `json:"bundle,omitempty"`
}

// AppResidues lists directories under macOS Application Support / Caches /
// Containers whose bundle ID has no matching app in /Applications.
// It only lists; removal goes through the normal clean pipeline.
func AppResidues(ctx context.Context, home string) []Residue {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	installed := map[string]bool{}
	if apps, err := os.ReadDir("/Applications"); err == nil {
		for _, a := range apps {
			if strings.HasSuffix(a.Name(), ".app") {
				installed[strings.TrimSuffix(strings.ToLower(a.Name()), ".app")] = true
			}
		}
	}
	roots := []string{
		filepath.Join(home, "Library", "Application Support"),
		filepath.Join(home, "Library", "Caches"),
		filepath.Join(home, "Library", "Containers"),
	}
	var out []Residue
	seen := map[string]bool{}
	for _, root := range roots {
		if ctx.Err() != nil {
			break
		}
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			name := strings.ToLower(e.Name())
			base := name
			if i := strings.LastIndex(base, "."); i >= 0 {
				base = base[:i]
			}
			base = strings.TrimSuffix(base, "-")
			if installed[name] || installed[base] {
				continue
			}
			p := filepath.Join(root, e.Name())
			if seen[p] {
				continue
			}
			seen[p] = true
			out = append(out, Residue{Path: p, Bundle: e.Name()})
			if len(out) >= 500 {
				break
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Bundle < out[j].Bundle })
	return out
}
