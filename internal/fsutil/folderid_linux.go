//go:build linux

package fsutil

import (
	"fmt"

	"golang.org/x/sys/unix"
)

// FolderID tells the folder at path from any other, also from one that has the
// same path later. It stays when the folder is moved on its disk, and is empty
// when there is no folder or the system does not say.
func FolderID(path string) string {
	var st unix.Statx_t
	if unix.Statx(unix.AT_FDCWD, path, 0, unix.STATX_TYPE|unix.STATX_INO|unix.STATX_BTIME, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFDIR {
		return ""
	}
	return fmt.Sprintf("%x-%x-%x", st.Ino, st.Btime.Sec, st.Btime.Nsec)
}
