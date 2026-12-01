package diskanalysis

// Reveal 在系统文件管理器中定位显示该路径（macOS: open -R）。
// 返回错误信息（空串表示成功）；路径不存在时返回错误。
func Reveal(path string) string { return reveal(path) }
