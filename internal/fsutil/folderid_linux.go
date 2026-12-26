//go:build linux

package fsutil

import (
	"fmt"

	"golang.org/x/sys/unix"
)

// FolderID tells the folder at path from any other, also from one that has the
// same path later. It stays when the folder is moved on its disk, and is empty
// when there is no folder or the system does not say. SameFolder compares two.
func FolderID(path string) string {
	var st unix.Statx_t
	if unix.Statx(unix.AT_FDCWD, path, 0, unix.STATX_TYPE|unix.STATX_INO|unix.STATX_BTIME, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFDIR {
		return ""
	}
	id := fmt.Sprintf("%x-%x-%x", st.Ino, st.Btime.Sec, st.Btime.Nsec)
	if !keepsIDs(path) {
		return passing + id
	}
	return id
}

// keepsIDs reports whether path is on a disk that keeps the IDs.
func keepsIDs(path string) bool {
	var disk unix.Statfs_t
	if unix.Statfs(path, &disk) != nil {
		return false
	}
	switch uint32(disk.Type) {
	case unix.EXT4_SUPER_MAGIC, unix.BTRFS_SUPER_MAGIC, unix.XFS_SUPER_MAGIC, unix.F2FS_SUPER_MAGIC, unix.BCACHEFS_SUPER_MAGIC, unix.TMPFS_MAGIC, 0x2fc12fc1: // ZFS
		return true
	}
	return false
}
