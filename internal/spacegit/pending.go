package spacegit

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"time"

	"github.com/go-git/go-git/v5/plumbing/object"
)

func contentHash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// EditedDuringMerge returns the files of an unfinished merge that hold work
// AbortMerge would throw away: conflicts already resolved, and documents
// edited since the merge began. New files stay, so they are not among them.
func EditedDuringMerge(root string) ([]string, error) {
	snap, err := Status(root)
	if err != nil || snap.PendingMerge == nil {
		return nil, err
	}
	unlock := lockRepo(root)
	defer unlock()
	repo, err := openRepo(root)
	if err != nil {
		return nil, err
	}
	var before *object.Tree
	if head, err := repo.Head(); err == nil {
		if c, err := repo.CommitObject(head.Hash()); err == nil {
			before, _ = c.Tree()
		}
	}
	var edited []string
	for _, ch := range snap.Changes {
		dst, err := resolveRepoPath(root, ch.Path)
		if err != nil {
			continue
		}
		data, err := os.ReadFile(dst)
		if err != nil {
			continue
		}
		was, had, _ := readTreeFile(before, ch.Path)
		hash, wrote := snap.PendingMerge.Written[ch.Path]
		switch {
		case had && string(was) == string(data), wrote && hash == contentHash(data), !had && !wrote:
		default:
			edited = append(edited, ch.Path)
		}
	}
	return edited, nil
}

// MergeSince returns when the unfinished merge was last worked on, or the
// zero time without one.
func MergeSince(root string) time.Time {
	info, err := os.Stat(pendingMergePath(root))
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}
