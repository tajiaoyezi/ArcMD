package spacegit

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
)

// ErrDirtyWorktree is returned by Pull, RewindToCommit and SwitchBranch when a
// file has changes that no commit has, from before or from while they ran.
var ErrDirtyWorktree = errors.New("working tree has uncommitted changes")

// isWorktreeDirty also returns what the index lists otherwise than the last
// commit, although the files are as they were committed. So they may be in a
// merge whose conflicts are settled, and it waits for a commit all the same.
func isWorktreeDirty(root string, repo *git.Repository, wt *git.Worktree) (dirty bool, listed []fileChange, err error) {
	if pm, err := loadPendingMergeUnlocked(root); pm != nil || err != nil {
		return true, nil, err
	}
	st, err := workingStatus(root, repo, wt)
	if err != nil {
		return false, nil, err
	}
	head, err := lastTree(repo)
	if err != nil {
		return false, nil, err
	}
	modes := tellsModes(repo)
	for rel, fs := range st {
		switch {
		case isIgnoredPath(rel), fs.Worktree == git.Unmodified && fs.Staging == git.Unmodified:
		case !asCommitted(root, head, rel, fs, modes):
			return true, nil, nil
		default:
			listed = append(listed, fileChange{rel: rel, to: entryOf(head, rel)})
		}
	}
	return false, listed, nil
}

// RewindToCommit creates a new branch (checkpoint-2, checkpoint-3, ...) pointing
// at commitHash and checks it out, preserving the previous branch on a side lane.
// kept names the branch that was made for the version before, if it was on none.
// Returns ErrDirtyWorktree if non-ignored uncommitted changes exist.
func RewindToCommit(root, commitHash string) (newBranch, kept string, err error) {
	if root == "" {
		return "", "", errors.New("empty repository root")
	}
	unlock := lockRepo(root)
	defer unlock()
	repo, wt, err := openClean(root)
	if err != nil {
		return "", "", err
	}
	targetHash := plumbing.NewHash(commitHash)
	if _, err := repo.CommitObject(targetHash); err != nil {
		return "", "", fmt.Errorf("commit not found: %w", err)
	}
	newBranch = freeCheckpoint(repo)
	if kept, err = moveTo(root, repo, wt, plumbing.NewBranchReferenceName(newBranch), plumbing.ZeroHash, targetHash); err != nil {
		return "", "", fmt.Errorf("rewind checkout: %w", err)
	}
	_ = savePendingMerge(root, nil)
	return newBranch, kept, nil
}

// SwitchBranch checks out an existing local branch if the working tree is
// clean. kept is as for RewindToCommit.
func SwitchBranch(root, name string) (kept string, err error) {
	if root == "" {
		return "", errors.New("empty repository root")
	}
	unlock := lockRepo(root)
	defer unlock()
	repo, wt, err := openClean(root)
	if err != nil {
		return "", err
	}
	branch, err := repo.Reference(plumbing.NewBranchReferenceName(name), true)
	if err == nil {
		err = openElsewhere(root, repo, name)
	}
	if err != nil {
		return "", fmt.Errorf("switch branch: %w", err)
	}
	if kept, err = moveTo(root, repo, wt, branch.Name(), branch.Hash(), branch.Hash()); err != nil {
		return "", fmt.Errorf("switch branch: %w", err)
	}
	return kept, nil
}

// openClean opens a repository whose files are all committed, or answers with
// ErrDirtyWorktree. A merge is committed from the index, so that lists them
// then, whatever another program made of it. The caller holds the repository.
func openClean(root string) (*git.Repository, *git.Worktree, error) {
	if err := unfinished(root); err != nil {
		return nil, nil, err
	}
	repo, wt, err := openTree(root)
	if err != nil {
		return nil, nil, err
	}
	dirty, listed, err := isWorktreeDirty(root, repo, wt)
	switch {
	case err != nil:
	case dirty:
		err = ErrDirtyWorktree
	case len(listed) > 0:
		err = indexChanges(repo, listed)
	}
	return repo, wt, err
}

func validateBranchName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "HEAD" || plumbing.NewBranchReferenceName(name).Validate() != nil || !systemHolds(name) {
		return "", fmt.Errorf("invalid branch name %q", name)
	}
	return name, nil
}

// BranchTakenError tells of a branch that keeps another from being made.
type BranchTakenError struct{ Name string }

func (e *BranchTakenError) Error() string { return fmt.Sprintf("branch %q already exists", e.Name) }

// checkFree answers with BranchTakenError if a branch has the name, which many
// disks also find in another case, or one of the two would be the folder that
// holds the other.
func checkFree(repo *git.Repository, name string) error {
	refs, err := repo.Branches()
	if err != nil {
		return err
	}
	want := strings.ToLower(name) + "/"
	return refs.ForEach(func(ref *plumbing.Reference) error {
		have := strings.ToLower(ref.Name().Short()) + "/"
		if strings.HasPrefix(have, want) || strings.HasPrefix(want, have) {
			return &BranchTakenError{ref.Name().Short()}
		}
		return nil
	})
}

// CreateBranch creates a new local branch at HEAD and switches to it (preserving
// working tree). It answers with ErrDirtyWorktree while a merge is not committed.
func CreateBranch(root, name string) error {
	if root == "" {
		return errors.New("empty repository root")
	}
	cleanName, err := validateBranchName(name)
	if err != nil {
		return err
	}
	unlock := lockRepo(root)
	defer unlock()

	repo, err := openRepo(root)
	if err != nil {
		return err
	}
	pm, err := loadPendingMergeUnlocked(root)
	if err != nil {
		return err
	}
	if pm != nil {
		return ErrDirtyWorktree // the branch it began on is to have it
	}
	if err := unfinished(root); err != nil {
		return err
	}
	if err := checkFree(repo, cleanName); err != nil {
		return err
	}
	branchRef := plumbing.NewBranchReferenceName(cleanName)
	// Without a commit there is only the name, and the first one goes there.
	head, err := repo.Head()
	if err == nil {
		err = repo.Storer.SetReference(plumbing.NewHashReference(branchRef, head.Hash()))
	}
	if err != nil && !errors.Is(err, plumbing.ErrReferenceNotFound) {
		return err
	}
	return repo.Storer.SetReference(plumbing.NewSymbolicReference(plumbing.HEAD, branchRef))
}

// DeleteBranch removes a non-active local branch reference.
func DeleteBranch(root, name string) error {
	if root == "" {
		return errors.New("empty repository root")
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("branch name cannot be empty")
	}
	unlock := lockRepo(root)
	defer unlock()

	repo, err := openRepo(root)
	if err != nil {
		return err
	}
	if head, err := repo.Head(); err == nil && head != nil && head.Name().IsBranch() && head.Name().Short() == name {
		return errors.New("cannot delete the currently active branch")
	}
	if err := openElsewhere(root, repo, name); err != nil {
		return err
	}
	return repo.Storer.RemoveReference(plumbing.NewBranchReferenceName(name))
}

// BranchOpenError tells of a branch that is the current one in another folder
// of the same repository. That folder would not notice what is done to the
// branch from here, and seem to have changes that undo it.
type BranchOpenError struct{ Name, Folder string }

func (e *BranchOpenError) Error() string {
	return fmt.Sprintf("branch %q is the current one in %s", e.Name, e.Folder)
}

// openElsewhere answers with BranchOpenError if another working tree of the
// repository, one made with `git worktree add` or the first one, has the branch.
func openElsewhere(root string, repo *git.Repository, name string) error {
	common := commonDir(root)
	trees := map[string]string{} // the folders by where their HEAD is
	if cfg, err := repo.Config(); err == nil && !cfg.Core.IsBare {
		trees[common] = filepath.Dir(common)
	}
	others, _ := os.ReadDir(filepath.Join(common, "worktrees"))
	for _, d := range others {
		dir := filepath.Join(common, "worktrees", d.Name())
		if at, err := os.ReadFile(filepath.Join(dir, "gitdir")); err == nil {
			trees[dir] = filepath.Dir(under(dir, string(at)))
		}
	}
	for dir, folder := range trees {
		if sameFile(dir, gitDir(root)) || !IsRepo(folder) {
			continue // this one, or one that is gone
		}
		head, err := os.ReadFile(filepath.Join(dir, "HEAD"))
		if err == nil && strings.TrimSpace(string(head)) == "ref: refs/heads/"+name {
			return &BranchOpenError{name, folder}
		}
	}
	return nil
}

func sameFile(a, b string) bool {
	x, err := os.Stat(a)
	y, err2 := os.Stat(b)
	return err == nil && err2 == nil && os.SameFile(x, y)
}

// ListBranches returns all local branches sorted alphabetically.
func ListBranches(root string) ([]BranchInfo, error) {
	if !IsRepo(root) {
		return nil, nil
	}
	unlock := lockRepo(root)
	defer unlock()
	repo, err := openRepo(root)
	if err != nil {
		return nil, err
	}
	current := ""
	detached := false
	if head, err := repo.Head(); err == nil && head != nil {
		if head.Name().IsBranch() {
			current = head.Name().Short()
		} else {
			detached = true
		}
	}
	return listBranchesFromRepo(repo, current, detached)
}

func listBranchesFromRepo(repo *git.Repository, current string, detached bool) ([]BranchInfo, error) {
	var out []BranchInfo
	bIter, err := repo.Branches()
	if err != nil {
		return nil, err
	}
	err = bIter.ForEach(func(ref *plumbing.Reference) error {
		name := ref.Name().Short()
		out = append(out, BranchInfo{
			Name:      name,
			Hash:      ref.Hash().String(),
			IsCurrent: !detached && name == current,
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}
