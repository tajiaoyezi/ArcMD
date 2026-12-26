package spacegit

import (
	"bytes"
	"cmp"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// reachSet is every commit some branches lead to. It always holds the
// ancestors of what it holds, so a walk may stop at any commit in it.
type reachSet struct {
	tips map[plumbing.Hash]bool
	all  map[plumbing.Hash]bool
	cut  []plumbing.Hash // where a shallow clone ended
}

var (
	reachMu    sync.Mutex
	reachCache = map[string]*reachSet{}
)

// walkCommits visits every commit reachable from tips that stop does not
// have, each once, and returns the commits of stop it ran into.
func walkCommits(repo *git.Repository, tips []plumbing.Hash, stop map[plumbing.Hash]bool, visit func(plumbing.Hash)) (met map[plumbing.Hash]bool) {
	met = map[plumbing.Hash]bool{}
	seen := map[plumbing.Hash]bool{}
	stack := append([]plumbing.Hash(nil), tips...)
	for len(stack) > 0 {
		h := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if h.IsZero() || seen[h] {
			continue
		}
		seen[h] = true
		if stop[h] {
			met[h] = true
			continue
		}
		c, err := repo.CommitObject(h)
		if err != nil {
			continue // a shallow clone ends here
		}
		visit(h)
		stack = append(stack, c.ParentHashes...)
	}
	return met
}

// reachable returns every commit tips lead to. What it found for key is kept:
// history mostly grows, so the next call only walks what is new. A tip that
// went away without a newer one taking its place starts the set over, because
// it may have been the only way to some commits. The caller holds the
// repository's lock and must not change the result.
func reachable(repo *git.Repository, key string, tips []plumbing.Hash) map[plumbing.Hash]bool {
	reachMu.Lock()
	defer reachMu.Unlock()
	now := make(map[plumbing.Hash]bool, len(tips))
	for _, h := range tips {
		now[h] = true
	}
	cut, _ := repo.Storer.Shallow()
	set := reachCache[key]
	if set != nil && !slices.Equal(set.cut, cut) {
		set = nil
	}
	if set != nil {
		var fresh []plumbing.Hash
		met := walkCommits(repo, tips, set.all, func(h plumbing.Hash) { fresh = append(fresh, h) })
		for h := range set.tips {
			if !now[h] && !met[h] {
				set = nil
				break
			}
		}
		if set != nil {
			for _, h := range fresh {
				set.all[h] = true
			}
		}
	}
	if set == nil {
		set = &reachSet{all: map[plumbing.Hash]bool{}}
		walkCommits(repo, tips, nil, func(h plumbing.Hash) { set.all[h] = true })
	}
	set.tips, set.cut = now, cut
	reachCache[key] = set
	return set.all
}

// mergeBase returns the last commit that the history of local has in common
// with theirs, or nil.
func mergeBase(repo *git.Repository, local plumbing.Hash, theirs map[plumbing.Hash]bool) *object.Commit {
	if all := mergeBases(repo, local, theirs); len(all) > 0 {
		return all[0]
	}
	return nil
}

// mergeBases returns the commits that the history of local has in common with
// theirs and none of which is part of the history of another, the last one
// first. There are several where two branches were merged into each other. go-git's
// own search fails in a shallow clone, also when they are there.
func mergeBases(repo *git.Repository, local plumbing.Hash, theirs map[plumbing.Hash]bool) []*object.Commit {
	both := walkCommits(repo, []plumbing.Hash{local}, theirs, func(plumbing.Hash) {})
	var found []*object.Commit
	var before []plumbing.Hash
	for h := range both {
		if c, err := repo.CommitObject(h); err == nil {
			found = append(found, c)
			before = append(before, c.ParentHashes...)
		}
	}
	walkCommits(repo, before, nil, func(h plumbing.Hash) { delete(both, h) })
	found = slices.DeleteFunc(found, func(c *object.Commit) bool { return !both[c.Hash] })
	slices.SortFunc(found, func(a, b *object.Commit) int {
		return cmp.Or(b.Committer.When.Compare(a.Committer.When), bytes.Compare(b.Hash[:], a.Hash[:]))
	})
	return found
}

// commonFiles are the files of the versions that two histories have in common,
// merged as those of two sides are. A file that they changed in different ways
// is none of them: either version would undo what the other one has.
func commonFiles(repo *git.Repository, bases []*object.Commit) (map[string]object.TreeEntry, error) {
	common := map[string]object.TreeEntry{}
	for i, base := range bases {
		files, err := commitFiles(repo, base.Hash)
		if err != nil {
			return nil, err
		}
		if i == 0 {
			common = files
			continue
		}
		began := map[string]object.TreeEntry{}
		history := map[plumbing.Hash]bool{}
		walkCommits(repo, []plumbing.Hash{base.Hash}, nil, func(h plumbing.Hash) { history[h] = true })
		if both := mergeBase(repo, bases[0].Hash, history); both != nil {
			if began, err = commitFiles(repo, both.Hash); err != nil {
				return nil, err
			}
		}
		for _, rel := range allPaths(common, files) {
			switch is, was := files[rel], began[rel]; {
			case common[rel] == is, is == was:
			case common[rel] == was && !is.Hash.IsZero():
				common[rel] = is
			default:
				delete(common, rel)
			}
		}
	}
	return common, nil
}

// countBeyond returns how many commits tip leads to that known does not have.
func countBeyond(repo *git.Repository, tip plumbing.Hash, known map[plumbing.Hash]bool) int {
	n := 0
	walkCommits(repo, []plumbing.Hash{tip}, known, func(plumbing.Hash) { n++ })
	return n
}

// remoteTips returns the commits the remote-tracking branches of remote show.
func remoteTips(repo *git.Repository, remote string) []plumbing.Hash {
	refs, err := repo.References()
	if err != nil {
		return nil
	}
	var tips []plumbing.Hash
	prefix := remote + "/"
	_ = refs.ForEach(func(ref *plumbing.Reference) error {
		if ref.Type() == plumbing.HashReference && ref.Name().IsRemote() && strings.HasPrefix(ref.Name().Short(), prefix) {
			tips = append(tips, ref.Hash())
		}
		return nil
	})
	return tips
}

// strayCommits returns how many commits tip leads to that none of the
// references does which count.
func strayCommits(repo *git.Repository, tip plumbing.Hash, counts func(plumbing.ReferenceName) bool) (int, error) {
	refs, err := repo.References()
	if err != nil {
		return 0, err
	}
	var others []plumbing.Hash
	err = refs.ForEach(func(ref *plumbing.Reference) error {
		if ref.Type() == plumbing.HashReference && counts(ref.Name()) {
			others = append(others, ref.Hash())
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	kept := map[plumbing.Hash]bool{}
	walkCommits(repo, others, nil, func(h plumbing.Hash) { kept[h] = true })
	return countBeyond(repo, tip, kept), nil
}

// BranchOnlyCommits returns how many commits only the local branch name has:
// no other local branch, no remote-tracking branch and no detached HEAD leads
// to them, so nothing finds them again once the branch is deleted.
func BranchOnlyCommits(root, name string) (int, error) {
	unlock := lockRepo(root)
	defer unlock()
	repo, err := openRepo(root)
	if err != nil {
		return 0, err
	}
	branch, err := repo.Reference(plumbing.NewBranchReferenceName(name), true)
	if err != nil {
		return 0, err
	}
	return strayCommits(repo, branch.Hash(), func(ref plumbing.ReferenceName) bool {
		return ref != branch.Name() && (ref.IsBranch() || ref.IsRemote() || ref == plumbing.HEAD)
	})
}

// keepStray makes a branch for the commits at, where HEAD is without one, when
// nothing else leads to them, and returns its name: they could not be found
// again once HEAD is elsewhere.
func keepStray(repo *git.Repository, at plumbing.Hash) (string, error) {
	n, err := strayCommits(repo, at, func(ref plumbing.ReferenceName) bool { return ref != plumbing.HEAD })
	if err != nil || n == 0 {
		return "", err
	}
	name := freeCheckpoint(repo)
	return name, repo.Storer.SetReference(plumbing.NewHashReference(plumbing.NewBranchReferenceName(name), at))
}

// freeCheckpoint returns the first of checkpoint-2, checkpoint-3 and so on
// that no branch has, neither here nor on a remote.
func freeCheckpoint(repo *git.Repository) string {
	taken := map[string]bool{}
	if refs, err := repo.References(); err == nil {
		_ = refs.ForEach(func(ref *plumbing.Reference) error {
			name := ref.Name().Short()
			if ref.Name().IsRemote() {
				_, name, _ = strings.Cut(name, "/")
			}
			taken[strings.ToLower(name)] = true
			return nil
		})
	}
	for n := 2; ; n++ {
		if name := fmt.Sprintf("checkpoint-%d", n); !taken[name] {
			return name
		}
	}
}

// CommitsAfter returns how many commits tip leads to that base does not.
func CommitsAfter(root, base, tip string) (int, error) {
	unlock := lockRepo(root)
	defer unlock()
	repo, err := openRepo(root)
	if err != nil {
		return 0, err
	}
	kept := map[plumbing.Hash]bool{}
	walkCommits(repo, []plumbing.Hash{plumbing.NewHash(base)}, nil, func(h plumbing.Hash) { kept[h] = true })
	return countBeyond(repo, plumbing.NewHash(tip), kept), nil
}
