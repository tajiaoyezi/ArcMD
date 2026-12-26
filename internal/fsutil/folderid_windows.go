//go:build windows

package fsutil

import (
	"fmt"
	"os"
	"syscall"
)

// FolderID tells the folder at path from any other, also from one that has the
// same path later. It stays when the folder is moved on its disk, and is empty
// when there is no folder or the system does not say.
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
	return fmt.Sprintf("%x-%x-%x", info.FileIndexHigh, info.FileIndexLow, info.CreationTime.Nanoseconds())
}
