//go:build windows

package openpath

import (
	"errors"
	"syscall"
	"unsafe"
)

// Open 使用 ShellExecuteW 打开或定位路径。
//
// 与 `cmd /c start` 的关键区别：ShellExecuteW 把路径当作**单个参数**传给
// 壳层，不会做 cmd 元字符解析，因此 `&`、`^`、`|`、`%` 等都不会被解释，
// `.exe` 也不会被当作命令拼接执行。这消除了渲染层被注入后借 `start`
// 执行任意程序的通道。
func Open(path string, kind Kind) error {
	clean, err := Validate(path, kind)
	if err != nil {
		return err
	}
	if kind == Reveal {
		// "explorer.exe /select,<path>"：路径仍作为独立参数传给 explorer，
		// 不经过 cmd。explorer 打开后常返回非零退出码，故只关心调用是否失败。
		if err := shellExecute("explorer.exe", "/select,"+clean); err != nil {
			return err
		}
		return nil
	}
	return shellExecute(clean, "")
}

var (
	modshell32       = syscall.NewLazyDLL("shell32.dll")
	procShellExecute = modshell32.NewProc("ShellExecuteW")
)

// SW_SHOWNORMAL 与资源管理器双击行为一致。
const swShowNormal = 1

// shellExecute 调用 ShellExecuteW；返回值 > 32 表示成功。
func shellExecute(file, params string) error {
	f, err := syscall.UTF16PtrFromString(file)
	if err != nil {
		return err
	}
	var p *uint16
	if params != "" {
		if p, err = syscall.UTF16PtrFromString(params); err != nil {
			return err
		}
	}
	if procShellExecute.Find() != nil {
		return errors.New("ShellExecuteW 不可用")
	}
	ret, _, _ := procShellExecute.Call(
		0,
		uintptr(unsafe.Pointer(f)),
		uintptr(unsafe.Pointer(p)),
		0,
		0,
		swShowNormal,
	)
	if ret <= 32 {
		return errors.New("无法打开文件管理器")
	}
	return nil
}
