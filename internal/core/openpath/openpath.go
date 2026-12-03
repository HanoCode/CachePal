// Package openpath 统一「在文件管理器里打开 / 定位路径」的实现。
//
// 为什么需要统一：这些函数都由 Wails 绑定暴露给渲染层，参数是任意字符串。
// 之前的实现直接在 Windows 上用 `cmd /c start "" <path>`，这等于把用户
// 输入交给 cmd 解释——`https://…` 会打开浏览器、`.exe` 会直接执行、
// `&`/`^` 等 cmd 元字符会被解析。渲染层一旦被注入（XSS 或 WebView 导航到
// 外部页面），这就是一条「任意程序执行」的通道。
//
// 因此这里：
//   - 只走平台原生 API（macOS `/usr/bin/open`、Windows ShellExecuteW、
//     Linux 系统目录里的 xdg-open），**绝不经过 shell/cmd**；
//   - 路径必须是绝对路径且存在；
//   - Windows 用 ShellExecuteW 打开（与资源管理器双击等价，但不会解析
//     cmd 元字符）；定位用 `explorer /select,` 但路径同样只作为单个参数传入。
package openpath

import (
	"fmt"
	"os"
	"path/filepath"
)

// Kind 决定打开方式。
type Kind int

const (
	// Reveal 在文件管理器中定位并选中路径。
	Reveal Kind = iota
	// OpenDir 在文件管理器中打开目录。
	OpenDir
	// OpenFile 用默认程序打开文件（仅用于受信路径，例如用户自己配置的规则文件）。
	OpenFile
)

// Validate 校验路径可用于打开：必须绝对、存在，且符合 Kind 的约束。
// 返回规范化后的绝对路径。
func Validate(path string, kind Kind) (string, error) {
	if path == "" {
		return "", fmt.Errorf("路径为空")
	}
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("必须使用绝对路径")
	}
	clean := filepath.Clean(path)
	fi, err := os.Lstat(clean)
	if err != nil {
		return "", fmt.Errorf("路径不存在")
	}
	if kind == OpenDir && !fi.IsDir() {
		return "", fmt.Errorf("不是目录")
	}
	return clean, nil
}
