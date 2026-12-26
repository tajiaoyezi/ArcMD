package fsutil

import "strings"

// passing begins the ID of a folder on a disk that may give it another one the
// next day: a FAT disk, one of another computer, or one that is not known.
const passing = "~"

// SameFolder reports whether two IDs are those of the same folder. That is not
// known when one is empty, or when they differ on disks that do not keep them.
func SameFolder(a, b string) (same, known bool) {
	if a == "" || b == "" || a == b {
		return a == b && a != "", a == b && a != ""
	}
	return false, !strings.HasPrefix(a, passing) || !strings.HasPrefix(b, passing)
}
