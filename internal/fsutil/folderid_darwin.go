//go:build darwin

package fsutil

import (
	"fmt"
	"syscall"
)

// FolderID tells the folder at path from any other, also from one that has the
// same path later. It stays when the folder is moved on its disk, and is empty
// when there is no folder or the system does not say.
func FolderID(path string) string {
	var st syscall.Stat_t
	if syscall.Stat(path, &st) != nil || st.Mode&syscall.S_IFMT != syscall.S_IFDIR {
		return ""
	}
	return fmt.Sprintf("%x-%x-%x", st.Ino, st.Birthtimespec.Sec, st.Birthtimespec.Nsec)
}
