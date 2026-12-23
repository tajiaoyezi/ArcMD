package spacegit

import (
	"os"
	"time"
)

// MergeSince returns when the unfinished merge was last worked on, or the
// zero time without one.
func MergeSince(root string) time.Time {
	info, err := os.Stat(pendingMergePath(root))
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}
