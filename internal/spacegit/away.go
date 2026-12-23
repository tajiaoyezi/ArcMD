package spacegit

import (
	"slices"
	"strings"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
)

// Elsewhere returns which of these files and folders the open version lacks but
// another one has: the newest of a branch, or one somebody went back to. They
// are gone only until that version is open again. What the open version has too
// was deleted by someone.
//
// It does not wait for the repository's lock, so that a window can ask.
func Elsewhere(root string, rels []string) map[string]bool {
	if len(rels) == 0 || !IsRepo(root) {
		return nil
	}
	repo, err := openRepo(root)
	if err != nil {
		return nil
	}
	head, err := repo.Head()
	if err != nil {
		return nil
	}
	left := slices.DeleteFunc(slices.Clone(rels), func(rel string) bool { return versionHas(repo, head.Hash(), rel) })
	var versions []plumbing.Hash
	if branches, err := repo.Branches(); err == nil {
		_ = branches.ForEach(func(ref *plumbing.Reference) error {
			versions = append(versions, ref.Hash())
			return nil
		})
	}
	for _, act := range slices.Backward(readActivityUnlocked(root)) {
		if act.Kind == ActivityRewind {
			versions = append(versions, plumbing.NewHash(act.Commit))
		}
	}
	away, asked := map[string]bool{}, map[plumbing.Hash]bool{head.Hash(): true}
	for _, v := range versions {
		if len(left) == 0 {
			break
		}
		if asked[v] {
			continue
		}
		asked[v] = true
		left = slices.DeleteFunc(left, func(rel string) bool {
			if versionHas(repo, v, rel) {
				away[rel] = true
			}
			return away[rel]
		})
	}
	return away
}

// versionHas reports whether a commit has the file or the folder rel.
func versionHas(repo *git.Repository, commit plumbing.Hash, rel string) bool {
	c, err := repo.CommitObject(commit)
	if err != nil {
		return false
	}
	at := c.TreeHash
	for _, name := range strings.Split(rel, "/") {
		tree, err := repo.TreeObject(at)
		if err != nil {
			return false
		}
		found := false
		for _, e := range tree.Entries {
			if e.Name == name {
				at, found = e.Hash, true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}
