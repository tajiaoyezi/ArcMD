package spacegit

import (
	"strings"
	"sync"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
)

// reachSet is every commit some branches lead to. It always holds the
// ancestors of what it holds, so a walk may stop at any commit in it.
type reachSet struct {
	tips map[plumbing.Hash]bool
	all  map[plumbing.Hash]bool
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
	set := reachCache[key]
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
	set.tips = now
	reachCache[key] = set
	return set.all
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
	refs, err := repo.References()
	if err != nil {
		return 0, err
	}
	var others []plumbing.Hash
	err = refs.ForEach(func(ref *plumbing.Reference) error {
		if ref.Type() == plumbing.HashReference && ref.Name() != branch.Name() &&
			(ref.Name().IsBranch() || ref.Name().IsRemote() || ref.Name() == plumbing.HEAD) {
			others = append(others, ref.Hash())
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	kept := map[plumbing.Hash]bool{}
	walkCommits(repo, others, nil, func(h plumbing.Hash) { kept[h] = true })
	return countBeyond(repo, branch.Hash(), kept), nil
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
