//go:build darwin

package fsutil

import (
	"fmt"
	"syscall"
)

// FolderID tells the folder at path from any other, also from one that has the
// same path later. It stays when the folder is moved on its disk, and is empty
// when there is no folder or the system does not say. On FAT disks and those of
// other computers it might be another one the next day, so there it is empty too.
func FolderID(path string) string {
	var st syscall.Stat_t
	if syscall.Stat(path, &st) != nil || st.Mode&syscall.S_IFMT != syscall.S_IFDIR {
		return ""
	}
	var disk syscall.Statfs_t
	if syscall.Statfs(path, &disk) != nil {
		return ""
	}
	var kind []byte
	for _, c := range disk.Fstypename {
		if c == 0 {
			break
		}
		kind = append(kind, byte(c))
	}
	if k := string(kind); k != "apfs" && k != "hfs" {
		return ""
	}
	return fmt.Sprintf("%x-%x-%x", st.Ino, st.Birthtimespec.Sec, st.Birthtimespec.Nsec)
}
