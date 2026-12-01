//go:build windows

package scan

import (
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

// hardLinkKey returns (volume serial, file index), the Windows equivalent of
// (dev, inode). Two hard links share both values, so the scanner counts the
// bytes once. FILE_READ_ATTRIBUTES is enough and works on files held open by
// other apps.
func hardLinkKey(path string, fi os.FileInfo) (string, bool) {
	if !fi.Mode().IsRegular() {
		return "", false
	}
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", false
	}
	h, err := windows.CreateFile(p, windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return "", false
	}
	defer windows.CloseHandle(h)
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return "", false
	}
	if info.NumberOfLinks <= 1 {
		return "", false
	}
	return fmt.Sprintf("%d:%d-%d", info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow), true
}
