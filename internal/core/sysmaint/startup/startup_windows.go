//go:build windows

// Windows 启动项第一版：只读列出三处来源（docs/sysmaint-design.md §3.3）。
// HKLM 项标记系统级（需管理员，CachePal 不修改）；第三方 HKCU 项的删除留待二期。

package startup

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

var (
	advapi32          = syscall.NewLazyDLL("advapi32.dll")
	procRegOpenKeyEx  = advapi32.NewProc("RegOpenKeyExW")
	procRegQueryValue = advapi32.NewProc("RegQueryValueExW")
	procRegEnumValue  = advapi32.NewProc("RegEnumValueW")
	procRegCloseKey   = advapi32.NewProc("RegCloseKeyW")
)

const (
	hkeyCurrentUser  = 0x80000001
	hkeyLocalMachine = 0x80000002
	keyRead          = 0x20019
)

// Scan 只读列出 HKCU Run、HKLM Run 与启动文件夹的启动项。
func Scan() ([]Item, error) {
	var items []Item
	// 注册表两处：HKCU（用户级）与 HKLM（系统级，只读）。
	for _, src := range []struct {
		root   uintptr
		subkey string
		source Source
	}{
		{hkeyCurrentUser, `Software\Microsoft\Windows\CurrentVersion\Run`, SourceUser},
		{hkeyLocalMachine, `Software\Microsoft\Windows\CurrentVersion\Run`, SourceSystem},
	} {
		for _, e := range regRunValues(src.root, src.subkey) {
			item := Item{
				Label:     e.name,
				Path:      src.subkey + `\` + e.name,
				Program:   e.command,
				RunAtLoad: true,
				Source:    src.source,
				Kind:      "登录项",
			}
			if src.source == SourceSystem {
				item.CanToggle = false
			} else {
				// 一期只读：CanToggle=false；二期接注册表删除时放开。
				item.CanToggle = false
			}
			items = append(items, item)
		}
	}
	// 启动文件夹（当前用户）。
	if home, err := os.UserHomeDir(); err == nil {
		startupDir := filepath.Join(home, "AppData", "Roaming", "Microsoft", "Windows", "Start Menu", "Programs", "Startup")
		if entries, err := os.ReadDir(startupDir); err == nil {
			for _, e := range entries {
				if e.IsDir() {
					continue
				}
				items = append(items, Item{
					Label:     strings.TrimSuffix(e.Name(), filepath.Ext(e.Name())),
					Path:      filepath.Join(startupDir, e.Name()),
					Program:   filepath.Join(startupDir, e.Name()),
					RunAtLoad: true,
					Source:    SourceUser,
					CanToggle: false, // 一期只读
					Kind:      "启动文件夹",
				})
			}
		}
	}
	return items, nil
}

type regValue struct {
	name    string
	command string
}

// regRunValues 枚举某 Run 键下的全部字符串值。
func regRunValues(root uintptr, subkey string) []regValue {
	key, ok := regOpen(root, subkey)
	if !ok {
		return nil
	}
	defer regClose(key)
	var out []regValue
	for i := 0; ; i++ {
		name, data, ok := regEnumString(key, i)
		if !ok {
			break
		}
		out = append(out, regValue{name: name, command: data})
	}
	return out
}

// —— 最小 winreg 封装（不引入 golang.org/x/sys，保持依赖克制）——

func regOpen(root uintptr, subkey string) (syscall.Handle, bool) {
	var key syscall.Handle
	subUTF16, _ := syscall.UTF16PtrFromString(subkey)
	r, _, _ := procRegOpenKeyEx.Call(
		root, uintptr(unsafe.Pointer(subUTF16)), 0, keyRead, uintptr(unsafe.Pointer(&key)))
	if r != 0 {
		return 0, false
	}
	return key, true
}

func regClose(key syscall.Handle) { procRegCloseKey.Call(uintptr(key)) }

func regEnumString(key syscall.Handle, index int) (string, string, bool) {
	var nameBuf [256]uint16
	var nameLen uint32 = uint32(len(nameBuf))
	var dataType uint32
	var dataBuf [1024]byte
	var dataLen uint32 = uint32(len(dataBuf))
	r, _, _ := procRegEnumValue.Call(
		uintptr(key), uintptr(index),
		uintptr(unsafe.Pointer(&nameBuf[0])), uintptr(unsafe.Pointer(&nameLen)),
		0, uintptr(unsafe.Pointer(&dataType)),
		uintptr(unsafe.Pointer(&dataBuf[0])), uintptr(unsafe.Pointer(&dataLen)))
	if r != 0 {
		return "", "", false
	}
	// 只取 REG_SZ（1）；其它类型跳过。
	if dataType != 1 {
		return "", "", false
	}
	name := syscall.UTF16ToString(nameBuf[:nameLen])
	data := strings.TrimRight(string(dataBuf[:dataLen]), "\x00")
	return name, data, true
}

// Disable/Enable 在 Windows 只读版本下不可用。
func Disable(item Item) ToggleResult {
	return ToggleResult{Outcome: ToggleDenied, Message: "Windows 启动项管理为只读（一期），可从任务管理器「启动应用」调整"}
}
func Enable(item Item) ToggleResult {
	return ToggleResult{Outcome: ToggleDenied, Message: "Windows 启动项管理为只读（一期），可从任务管理器「启动应用」调整"}
}

// 保持 exec 引用（未来二期可能用 reg.exe 读写）。
var _ = exec.Command
