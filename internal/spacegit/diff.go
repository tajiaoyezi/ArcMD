package spacegit

import (
	"os"
	"path/filepath"

	"github.com/Ciao1019/ArcMD/internal/merge"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// WorkingFileDiff returns HEAD vs working tree content and structured unified diff for rel.
func WorkingFileDiff(root, rel string) (oldText, newText string, diff merge.FileDiff, err error) {
	if root == "" {
		return "", "", merge.FileDiff{}, os.ErrInvalid
	}
	dst, err := resolveRepoPath(root, rel)
	if err != nil {
		return "", "", merge.FileDiff{}, err
	}
	unlock := lockRepo(root)
	defer unlock()
	repo, err := openRepo(root)
	if err != nil {
		return "", "", merge.FileDiff{}, err
	}
	rel = filepath.ToSlash(rel)
	if head, err := repo.Head(); err == nil && head != nil {
		if c, err := repo.CommitObject(head.Hash()); err == nil {
			if tr, err := c.Tree(); err == nil {
				if data, ok, _ := readTreeFile(tr, rel); ok {
					oldText = string(data)
				}
			}
		}
	}
	if f, err := readDisk(dst); err == nil {
		newText = string(f.data)
	}
	return oldText, newText, merge.UnifiedDiff(oldText, newText, 3), nil
}

// CommitFileDiff returns first-parent vs commitHash content and unified diff for rel.
func CommitFileDiff(root, commitHash, rel string) (oldText, newText string, diff merge.FileDiff, err error) {
	if root == "" {
		return "", "", merge.FileDiff{}, os.ErrInvalid
	}
	unlock := lockRepo(root)
	defer unlock()
	repo, err := openRepo(root)
	if err != nil {
		return "", "", merge.FileDiff{}, err
	}
	rel = filepath.ToSlash(rel)
	c, err := repo.CommitObject(plumbing.NewHash(commitHash))
	if err != nil {
		return "", "", merge.FileDiff{}, err
	}
	var oldTree, newTree *object.Tree
	newTree, _ = c.Tree()
	if c.NumParents() > 0 {
		if parent, err := c.Parent(0); err == nil {
			oldTree, _ = parent.Tree()
		}
	}
	if oldTree != nil {
		if data, ok, _ := readTreeFile(oldTree, rel); ok {
			oldText = string(data)
		}
	}
	if newTree != nil {
		if data, ok, _ := readTreeFile(newTree, rel); ok {
			newText = string(data)
		}
	}
	return oldText, newText, merge.UnifiedDiff(oldText, newText, 3), nil
}
