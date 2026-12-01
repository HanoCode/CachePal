package extras

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ResidueRisk is the three-tier risk classification (design-baseline §7.4):
//   - confirm: usually safe leftovers (Caches/Logs/Saved State/HTTPStorages/WebKit)
//   - review:  Application Support/Containers — per-item confirmation
//   - audit:   Group Containers/LaunchAgents/LaunchDaemons — audit only, never selected
type ResidueRisk string

const (
	ResidueConfirm ResidueRisk = "confirm"
	ResidueReview  ResidueRisk = "review"
	ResidueAudit   ResidueRisk = "audit"
)

// Residue is one candidate leftover directory from an uninstalled app.
type Residue struct {
	Path       string      `json:"path"`
	Bundle     string      `json:"bundle,omitempty"`
	BundleID   string      `json:"bundleId,omitempty"` // Info.plist CFBundleIdentifier / helper IDs
	Risk       ResidueRisk `json:"risk"`
	Selectable bool        `json:"selectable"` // always false at list time; user opts in explicitly
}

// residueRoot describes one search location and its risk tier.
type residueRoot struct {
	rel  string
	risk ResidueRisk
}

// residueRoots is the P1-4 full list (design-baseline §7.4).
// Group Containers / LaunchAgents / LaunchDaemons are audit-only.
var residueRoots = []residueRoot{
	{"Library/Caches", ResidueConfirm},
	{"Library/Logs", ResidueConfirm},
	{"Library/Saved Application State", ResidueConfirm},
	{"Library/HTTPStorages", ResidueConfirm},
	{"Library/WebKit", ResidueConfirm},
	{"Library/Application Support", ResidueReview},
	{"Library/Containers", ResidueReview},
	{"Library/Group Containers", ResidueAudit},
	{"Library/LaunchAgents", ResidueAudit},
	{"Library/LaunchDaemons", ResidueAudit},
}

// AppResidues lists leftover directories whose bundle name/ID has no matching
// app in /Applications (or ~/Applications). It only lists; removal goes through
// the normal clean pipeline. All candidates default to Selectable=false.
func AppResidues(ctx context.Context, home string) []Residue {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	installed := InstalledApps()
	extraIDs := installedHelperIDs()

	var out []Residue
	seen := map[string]bool{}
	for _, root := range residueRoots {
		if ctx.Err() != nil {
			break
		}
		dir := filepath.Join(home, filepath.FromSlash(root.rel))
		entries, err := os.ReadDir(dir)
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
			p := filepath.Join(dir, e.Name())
			bid := extractBundleID(p)
			if bid != "" && (installed[strings.ToLower(bid)] || extraIDs[strings.ToLower(bid)]) {
				continue
			}
			if seen[p] {
				continue
			}
			seen[p] = true
			out = append(out, Residue{
				Path: p, Bundle: e.Name(), BundleID: bid,
				Risk: root.risk, Selectable: false,
			})
			if len(out) >= 500 {
				break
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Bundle < out[j].Bundle })
	return out
}

// InstalledApps returns lowercase names of .app bundles in /Applications and
// ~/Applications. Used both for listing and the reinstall guard.
func InstalledApps() map[string]bool {
	installed := map[string]bool{}
	dirs := []string{"/Applications"}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		dirs = append(dirs, filepath.Join(home, "Applications"))
	}
	for _, dir := range dirs {
		if apps, err := os.ReadDir(dir); err == nil {
			for _, a := range apps {
				n := strings.ToLower(a.Name())
				if strings.HasSuffix(n, ".app") {
					installed[strings.TrimSuffix(n, ".app")] = true
				}
			}
		}
	}
	return installed
}

// ReinstallGuard reports whether any residual bundle has been reinstalled
// since it was listed. Call immediately before executing a clean run on
// residues; abort if true.
func ReinstallGuard(paths []string, residues []Residue) bool {
	installed := InstalledApps()
	byPath := map[string]Residue{}
	for _, r := range residues {
		byPath[r.Path] = r
	}
	for _, p := range paths {
		r, ok := byPath[p]
		if !ok {
			continue
		}
		name := strings.ToLower(r.Bundle)
		base := name
		if i := strings.LastIndex(base, "."); i >= 0 {
			base = base[:i]
		}
		if installed[name] || installed[base] || (r.BundleID != "" && installed[strings.ToLower(r.BundleID)]) {
			return true
		}
	}
	return false
}

// installedHelperIDs collects SMPrivilegedExecutables helper declarations
// from installed apps' Info.plist, improving bundle-ID matching precision.
func installedHelperIDs() map[string]bool {
	out := map[string]bool{}
	dirs := []string{"/Applications"}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		dirs = append(dirs, filepath.Join(home, "Applications"))
	}
	for _, dir := range dirs {
		apps, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, a := range apps {
			if !a.IsDir() || !strings.HasSuffix(strings.ToLower(a.Name()), ".app") {
				continue
			}
			raw, err := os.ReadFile(filepath.Join(dir, a.Name(), "Contents", "Info.plist"))
			if err != nil {
				continue
			}
			s := string(raw)
			if i := strings.Index(s, "SMPrivilegedExecutables"); i >= 0 {
				for _, id := range extractStringsAfter(s[i:]) {
					out[strings.ToLower(id)] = true
				}
			}
		}
	}
	return out
}

// extractBundleID reads CFBundleIdentifier from an XML Info.plist using a
// dependency-free key/string scan. Best effort; empty when absent.
func extractBundleID(dir string) string {
	for _, p := range []string{
		filepath.Join(dir, "Info.plist"),
		filepath.Join(dir, "Contents", "Info.plist"),
	} {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		s := string(raw)
		if i := strings.Index(s, "CFBundleIdentifier"); i >= 0 {
			if ids := extractStringsAfter(s[i:]); len(ids) > 0 {
				return ids[0]
			}
		}
	}
	return ""
}

// extractStringsAfter pulls <string>...</string> values after a key marker.
func extractStringsAfter(s string) []string {
	var out []string
	for {
		i := strings.Index(s, "<string>")
		if i < 0 {
			break
		}
		s = s[i+len("<string>"):]
		j := strings.Index(s, "</string>")
		if j < 0 {
			break
		}
		v := strings.TrimSpace(s[:j])
		if v != "" {
			out = append(out, v)
		}
		s = s[j+len("</string>"):]
		if len(out) >= 8 {
			break
		}
	}
	return out
}
