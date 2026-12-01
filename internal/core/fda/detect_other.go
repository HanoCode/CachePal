//go:build !darwin

package fda

// Detect is a no-op on non-macOS platforms: FDA is a macOS concept, so all
// categories are treated as available and zero UI behaviour changes.
func Detect() Detection {
	return Detection{Status: StatusFull, Granted: true, Detail: "FDA not applicable on this platform"}
}
