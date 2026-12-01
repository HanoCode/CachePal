//go:build !darwin

package services

// detectAPFS is a no-op off macOS (APFS local snapshots are macOS-only).
func detectAPFS() APFSDTO {
	return APFSDTO{Supported: false, Snapshots: []string{}}
}
