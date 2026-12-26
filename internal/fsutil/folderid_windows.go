//go:build windows

package fsutil

import (
	"fmt"
	"os"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

// FolderID tells the folder at path from any other, also from one that has the
// same path later. It stays when the folder is moved on its disk, and is empty
// when there is no folder or the system does not say. SameFolder compares two.
func FolderID(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	var info syscall.ByHandleFileInformation
	if syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &info) != nil || info.FileAttributes&syscall.FILE_ATTRIBUTE_DIRECTORY == 0 {
		return ""
	}
	id := fmt.Sprintf("%x-%x-%x", info.FileIndexHigh, info.FileIndexLow, info.CreationTime.Nanoseconds())
	if !keepsIDs(windows.Handle(f.Fd())) {
		return passing + id
	}
	return id
}

// keepsIDs reports whether h is on a disk of this computer that keeps the IDs.
func keepsIDs(h windows.Handle) bool {
	text := make([]uint16, windows.MAX_LONG_PATH)
	if _, err := windows.GetFinalPathNameByHandle(h, &text[0], uint32(len(text)), 0); err != nil || strings.HasPrefix(windows.UTF16ToString(text), `\\?\UNC\`) {
		return false
	}
	if windows.GetVolumeInformationByHandle(h, nil, 0, nil, nil, nil, &text[0], windows.MAX_PATH+1) != nil {
		return false
	}
	disk := windows.UTF16ToString(text)
	return disk == "NTFS" || disk == "ReFS"
}
