//go:build windows

// Windows 启动项第一版：只读列出三处来源（docs/sysmaint-design.md §3.3）。
// HKLM 项标记系统级（需管理员，CachePal 不修改）；第三方 HKCU 项的删除留待二期。

package startup

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

var (
	advapi32           = syscall.NewLazyDLL("advapi32.dll")
	procRegOpenKeyEx   = advapi32.NewProc("RegOpenKeyExW")
	procRegCreateKeyEx = advapi32.NewProc("RegCreateKeyExW")
	procRegQueryValue  = advapi32.NewProc("RegQueryValueExW")
	procRegSetValue    = advapi32.NewProc("RegSetValueExW")
	procRegDeleteValue = advapi32.NewProc("RegDeleteValueW")
	procRegEnumValue   = advapi32.NewProc("RegEnumValueW")
	procRegCloseKey    = advapi32.NewProc("RegCloseKeyW")
)

const (
	hkeyCurrentUser  = 0x80000001
	hkeyLocalMachine = 0x80000002
	keyRead          = 0x20019
	keyWrite         = 0x0003 // KEY_QUERY_VALUE | KEY_SET_VALUE
	regTypeSZ        = 1

	runSubkey    = `Software\Microsoft\Windows\CurrentVersion\Run`
	backupSubkey = `Software\CachePal\StartupBackup`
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
			if src.source == SourceUser {
				// HKCU Run 项可切换：备份原值到 CachePal 键后删除，启用时还原。
				item.CanToggle = true
				if _, hasBackup := regQueryString(hkeyCurrentUser, backupSubkey, e.name); hasBackup {
					item.Disabled = true
					item.RunAtLoad = false
				}
			} else {
				// HKLM 系统级保持只读（需管理员）。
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

// Disable 把 HKCU Run 值备份到 CachePal 键后删除。只处理用户级注册表项，
// HKLM 与启动文件夹保持只读；label 含路径分隔符一律拒绝（防止越出备份键）。
func Disable(item Item) ToggleResult {
	if item.Source != SourceUser || item.Kind != "登录项" || !validRunLabel(item.Label) {
		return ToggleResult{Outcome: ToggleDenied, Message: "该项为系统级或不受支持，拒绝操作"}
	}
	cur, ok := regQueryString(hkeyCurrentUser, runSubkey, item.Label)
	if !ok {
		return ToggleResult{Outcome: ToggleFailed, Message: "启动项已变化，请重新扫描"}
	}
	if cur != item.Program {
		return ToggleResult{Outcome: ToggleFailed, Message: "启动项命令已变化，请重新扫描"}
	}
	if _, backed := regQueryString(hkeyCurrentUser, backupSubkey, item.Label); backed {
		return ToggleResult{Outcome: ToggleOK, Message: "该项已处于禁用状态"}
	}
	if !regSetString(hkeyCurrentUser, backupSubkey, item.Label, cur) {
		return ToggleResult{Outcome: ToggleFailed, Message: "备份启动项失败，未做改动"}
	}
	if !regDeleteValue(hkeyCurrentUser, runSubkey, item.Label) {
		// 备份仍在，用户可手动还原；不静默丢弃。
		return ToggleResult{Outcome: ToggleFailed, Message: "删除启动项失败，备份已保留"}
	}
	return ToggleResult{Outcome: ToggleOK, Message: "已禁用，原命令已备份，可随时启用"}
}

// Enable 从备份键读回原命令并写回 HKCU Run，随后删除备份。
func Enable(item Item) ToggleResult {
	if item.Source != SourceUser || item.Kind != "登录项" || !validRunLabel(item.Label) {
		return ToggleResult{Outcome: ToggleDenied, Message: "该项为系统级或不受支持，拒绝操作"}
	}
	backup, ok := regQueryString(hkeyCurrentUser, backupSubkey, item.Label)
	if !ok {
		return ToggleResult{Outcome: ToggleFailed, Message: "未找到禁用备份，请在系统设置中处理"}
	}
	if !regSetString(hkeyCurrentUser, runSubkey, item.Label, backup) {
		return ToggleResult{Outcome: ToggleFailed, Message: "还原启动项失败，备份已保留"}
	}
	regDeleteValue(hkeyCurrentUser, backupSubkey, item.Label)
	return ToggleResult{Outcome: ToggleOK, Message: "已启用，恢复禁用前的命令"}
}

// —— 注册表写封装（与读封装同一套最小 syscall，不新增依赖）——

func regQueryString(root uintptr, subkey, name string) (string, bool) {
	key, ok := regOpen(root, subkey)
	if !ok {
		return "", false
	}
	defer regClose(key)
	nameUTF16, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return "", false
	}
	var typ uint32
	var buf [4096]byte
	var n uint32 = uint32(len(buf))
	r, _, _ := procRegQueryValue.Call(uintptr(key), uintptr(unsafe.Pointer(nameUTF16)), 0,
		uintptr(unsafe.Pointer(&typ)), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n)))
	if r != 0 || typ != regTypeSZ {
		return "", false
	}
	return strings.TrimRight(string(buf[:n]), "\x00"), true
}

func regSetString(root uintptr, subkey, name, value string) bool {
	key, ok := regCreate(subkey, root)
	if !ok {
		return false
	}
	defer regClose(key)
	nameUTF16, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return false
	}
	data := append(syscall.StringToUTF16(value), 0)
	r, _, _ := procRegSetValue.Call(uintptr(key), uintptr(unsafe.Pointer(nameUTF16)), 0,
		regTypeSZ, uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)*2))
	return r == 0
}

func regDeleteValue(root uintptr, subkey, name string) bool {
	key, ok := regOpenWith(root, subkey, keyWrite)
	if !ok {
		return false
	}
	defer regClose(key)
	nameUTF16, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return false
	}
	r, _, _ := procRegDeleteValue.Call(uintptr(key), uintptr(unsafe.Pointer(nameUTF16)))
	return r == 0
}

func regCreate(subkey string, root uintptr) (syscall.Handle, bool) {
	subUTF16, err := syscall.UTF16PtrFromString(subkey)
	if err != nil {
		return 0, false
	}
	var key syscall.Handle
	var disposition uint32
	r, _, _ := procRegCreateKeyEx.Call(root, uintptr(unsafe.Pointer(subUTF16)), 0, 0, 0,
		keyWrite, 0, uintptr(unsafe.Pointer(&key)), uintptr(unsafe.Pointer(&disposition)))
	if r != 0 {
		return 0, false
	}
	return key, true
}

func regOpenWith(root uintptr, subkey string, access uint32) (syscall.Handle, bool) {
	var key syscall.Handle
	subUTF16, _ := syscall.UTF16PtrFromString(subkey)
	r, _, _ := procRegOpenKeyEx.Call(root, uintptr(unsafe.Pointer(subUTF16)), 0, uintptr(access), uintptr(unsafe.Pointer(&key)))
	if r != 0 {
		return 0, false
	}
	return key, true
}
