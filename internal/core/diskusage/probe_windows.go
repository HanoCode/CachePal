//go:build windows

package diskusage

import (
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

var procGetCompressedFileSizeW = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetCompressedFileSizeW")

// probe 在 Windows 上用 GetCompressedFileSizeW 取实际分配大小（对稀疏与压缩
// 文件都有效）。ReFS 块克隆无用户态查询接口，CloneKnown=false。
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
	}
	u.fill()
	return u, nil
}

func volume(path string) (VolumeInfo, error) {
	return VolumeInfo{FSType: "windows", APFS: false, CloneAware: false}, nil
}
