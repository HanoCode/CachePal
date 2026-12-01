//go:build !darwin && !windows

package startup

// Linux 暂不做启动项管理（XDG autostart 为二期候选，见 docs/sysmaint-design.md §3.3）。

// Scan 返回空清单。
func Scan() ([]Item, error) { return []Item{}, nil }

// Disable / Enable 不可用。
func Disable(item Item) ToggleResult {
	return ToggleResult{Outcome: ToggleDenied, Message: "当前平台不支持启动项管理"}
}
func Enable(item Item) ToggleResult {
	return ToggleResult{Outcome: ToggleDenied, Message: "当前平台不支持启动项管理"}
}
