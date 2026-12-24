//go:build windows

package spacegit

import "syscall"

// isJunction tells whether path is a junction, a folder that Windows shows from
// some other place.
func isJunction(path string) bool {
	const mountPoint = 0xA0000003 // IO_REPARSE_TAG_MOUNT_POINT
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	var found syscall.Win32finddata
	h, err := syscall.FindFirstFile(name, &found)
	if err != nil {
		return false
	}
	_ = syscall.FindClose(h)
	return found.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0 && found.Reserved0 == mountPoint
}
