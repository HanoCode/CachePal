//go:build !darwin && !windows && !linux

package uninstall

import (
	"runtime"
	"strings"
)

// 非 macOS 平台的具体清单实现放在同平台文件中；这里保留通用的安全默认值。
func FindLeftovers(app App) []Leftover                                     { return nil }
func FindLeftoversWithIndex(app App, index map[string][]string) []Leftover { return nil }
func Protected(bundleID string) bool                                       { return strings.TrimSpace(bundleID) == "" }
func RunningBundleIDs() map[string]bool                                    { return map[string]bool{} }
func RunningBundleIDsKnown() bool                                          { return false }
func SiblingInstallExists(bundleID, excluding string) bool                 { return false }
func MarkIgnoredOrphan(bundleID string) bool                               { return false }

func IsIgnoredOrphan(bundleID string) bool                          { return false }
func PlatformName() string                                                 { return runtime.GOOS }
func InstalledApps() ([]App, error)                                        { return nil, ErrUnsupported }
func InstalledAppsWithReport() ([]App, ScanReport, error)                  { return nil, ScanReport{}, ErrUnsupported }
func StatSize(path string) int64                                           { return 0 }
