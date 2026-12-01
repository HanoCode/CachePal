//go:build darwin

package fda

import (
	"os"
	"path/filepath"
)

// detectPath is a protected file that requires Full Disk Access to read. We
// try the user's TCC.db first (present on every modern macOS), then Safari's
// CloudTabs.db as a second signal. A successful open+read means FDA is granted;
// EPERM/EACCES means denied. A missing file is inconclusive (StatusPartial).
func Detect() Detection {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return Detection{Status: StatusUnknown, Detail: "home dir unavailable"}
	}
	candidates := []string{
		filepath.Join(home, "Library", "Application Support", "com.apple.TCC", "TCC.db"),
		filepath.Join(home, "Library", "Safari", "CloudTabs.db"),
	}
	for _, p := range candidates {
		d := probe(p)
		if d.Status != StatusUnknown {
			return d
		}
	}
	return Detection{Status: StatusPartial, Detail: "protected probe files absent; FDA state unknown"}
}

// probe opens and actually reads one byte from p. os.Open alone is not enough:
// TCC must observe a read attempt to register the denial.
func probe(p string) Detection {
	f, err := os.Open(p)
	if err != nil {
		if os.IsPermission(err) {
			return Detection{Status: StatusDenied, Detail: "FDA denied: " + err.Error()}
		}
		if os.IsNotExist(err) {
			return Detection{Status: StatusUnknown, Detail: "probe absent"}
		}
		// Other errors (e.g. TCC blocking with EPERM wrapped) — treat as denied
		// conservatively so the UI folds protected categories rather than
		// showing a scan that will fail.
		return Detection{Status: StatusDenied, Detail: "FDA probe failed: " + err.Error()}
	}
	defer f.Close()
	buf := make([]byte, 1)
	if _, err := f.Read(buf); err != nil {
		if os.IsPermission(err) {
			return Detection{Status: StatusDenied, Detail: "FDA denied on read: " + err.Error()}
		}
		// A 0-byte SQLite file is still a successful read (EOF).
		return Detection{Status: StatusFull, Detail: "FDA granted"}
	}
	return Detection{Status: StatusFull, Granted: true, Detail: "FDA granted (read succeeded)"}
}
