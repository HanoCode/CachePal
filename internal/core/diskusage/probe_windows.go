//go:build windows

package diskusage

import (
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procGetCompressedFileSizeW     = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetCompressedFileSizeW")
	procCreateFileW                = windows.NewLazySystemDLL("kernel32.dll").NewProc("CreateFileW")
	procGetFileInformationByHandle = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetFileInformationByHandle")
	procCloseHandle                = windows.NewLazySystemDLL("kernel32.dll").NewProc("CloseHandle")
)

// byHandleFileInfo 对应 BY_HANDLE_FILE_INFORMATION：硬链接数（nNumberOfLinks）
// 与卷序列号 + 文件索引（配合判定同一文件的多条路径）。
type byHandleFileInfo struct {
	FileAttributes     uint32
	CreationTime       windows.Filetime
	LastAccessTime     windows.Filetime
	LastWriteTime      windows.Filetime
	VolumeSerialNumber uint32
	FileIndexHigh      uint32
	FileIndexLow       uint32
	NumberOfLinks      uint32
	// 其余字段本包不使用，按对齐补齐到 Windows 头文件的完整布局。
	_ uint32
	_ uint16
	_ [2]uint16
}

// probe 在 Windows 上用 GetCompressedFileSizeW 取实际分配大小（对稀疏与压缩
// 文件都有效）；硬链接数经 CreateFile + GetFileInformationByHandle 读取。
// ReFS 块克隆无用户态查询接口，CloneKnown=false。
func probe(path string) (FileUsage, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return FileUsage{}, err
	}
	u := FileUsage{Path: path, LogicalBytes: info.Size(), AllocatedBytes: info.Size(), HardLinks: 1}
	if info.Mode().IsRegular() {
		if p, perr := windows.UTF16PtrFromString(path); perr == nil {
			var high uint32
			low, _, callErr := procGetCompressedFileSizeW.Call(uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&high)))
			if uint32(low) != 0xFFFFFFFF || callErr == windows.ERROR_SUCCESS {
				u.AllocatedBytes = int64(high)<<32 | int64(uint32(low))
			}
		}
		if links, idx, ok := winHardLinkInfo(path); ok {
			u.HardLinks = links
			u.Inode = idx
		}
	}
	u.fill()
	return u, nil
}

// winHardLinkInfo 打开文件句柄读取硬链接数与文件索引；失败时保持默认值。
func winHardLinkInfo(path string) (links uint64, fileIndex uint64, ok bool) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, 0, false
	}
	handle, _, callErr := procCreateFileW.Call(
		uintptr(unsafe.Pointer(p)),
		uintptr(0x00000001),            // GENERIC_READ
		uintptr(0x00000001|0x00000002), // FILE_SHARE_READ | FILE_SHARE_WRITE
		0,
		uintptr(3),                     // OPEN_EXISTING
		uintptr(0x00000080|0x00000200), // FILE_ATTRIBUTE_NORMAL | FILE_FLAG_BACKUP_SEMANTICS（目录需要)
		0,
	)
	if handle == uintptr(windows.InvalidHandle) || callErr != windows.ERROR_SUCCESS {
		return 0, 0, false
	}
	defer procCloseHandle.Call(handle)

	var info byHandleFileInfo
	if r, _, callErr := procGetFileInformationByHandle.Call(handle, uintptr(unsafe.Pointer(&info))); r == 0 || callErr != windows.ERROR_SUCCESS {
		return 0, 0, false
	}
	if info.NumberOfLinks == 0 {
		info.NumberOfLinks = 1
	}
	// 文件索引 = 高 32 位拼低 32 位：Windows 无 inode，用唯一文件标识去重。
	idx := uint64(info.FileIndexHigh)<<32 | uint64(info.FileIndexLow)
	return uint64(info.NumberOfLinks), idx, true
}

func volume(path string) (VolumeInfo, error) {
	return VolumeInfo{FSType: "windows", APFS: false, CloneAware: false}, nil
}
