package spacegit

import (
	"os"
	"path/filepath"
	"sync"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// Versions reads files as two versions of a repository have them: a commit and
// the one before it, or the last commit and the folder as it is.
//
// It does not wait for the repository. It only reads commits, which never
// change, so it answers while a push or a fetch is under way.
type Versions struct {
	root     string
	mu       sync.Mutex // a tree remembers what was looked up in it
	old, new *object.Tree
	working  bool
}

// OpenVersions opens the versions around the commit hash, or without one the
// last commit and the folder.
func OpenVersions(root, hash string) (*Versions, error) {
	if root == "" {
		return nil, os.ErrInvalid
	}
	repo, err := openRepo(root)
	if err != nil {
		return nil, err
	}
	v := &Versions{root: root, working: hash == ""}
	if v.working {
		head, err := repo.Head()
		if err != nil { // nothing is committed yet
			return v, nil
		}
		c, err := repo.CommitObject(head.Hash())
		if err != nil {
			return nil, err
		}
		v.old, err = c.Tree()
		return v, err
	}
	c, err := repo.CommitObject(plumbing.NewHash(hash))
	if err != nil {
		return nil, err
	}
	if v.new, err = c.Tree(); err != nil {
		return nil, err
	}
	if c.NumParents() > 0 {
		parent, err := c.Parent(0)
		if err != nil {
			return nil, err
		}
		if v.old, err = parent.Tree(); err != nil {
			return nil, err
		}
	}
	return v, nil
}

// Old returns rel as it was, and whether there was such a file.
func (v *Versions) Old(rel string) ([]byte, bool, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return readTreeFile(v.old, filepath.ToSlash(rel))
}

// New returns rel as the later version has it, and whether it does.
func (v *Versions) New(rel string) ([]byte, bool, error) {
	if !v.working {
		v.mu.Lock()
		defer v.mu.Unlock()
		return readTreeFile(v.new, filepath.ToSlash(rel))
	}
	full, err := resolveRepoPath(v.root, rel)
	if err != nil {
		return nil, false, err
	}
	data, err := os.ReadFile(full)
	if os.IsNotExist(err) {
		return nil, false, nil
	}
	return data, err == nil, err
}
