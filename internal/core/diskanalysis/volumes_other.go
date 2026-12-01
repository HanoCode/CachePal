//go:build !darwin && !windows && !linux

package diskanalysis

// listVolumes 在其他平台返回空列表（前端允许手输路径兜底）。
func listVolumes() []Volume { return nil }
