package spacegit

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// ErrDirtyWorktree is returned by RewindToCommit or SwitchBranch when uncommitted changes exist.
var ErrDirtyWorktree = errors.New("working tree has uncommitted changes")

func isWorktreeDirty(root string, wt *git.Worktree) (bool, error) {
	if pm, _ := loadPendingMergeUnlocked(root); pm != nil && len(pm.Conflicts) > 0 {
		return true, nil
	}
	st, err := wt.Status()
	if err != nil {
		return false, err
	}
	for rawPath, fs := range st {
		if isIgnoredPath(rawPath) {
			continue
		}
		if fs.Worktree != git.Unmodified || fs.Staging != git.Unmodified {
			return true, nil
		}
	}
	return false, nil
}

// resetTracked makes the files Git tracks those of commit. go-git's own hard
// reset also removes every file it does not track: documents that were never
// committed, and what the space ignores, the version history in .arcmd among
// it.
func resetTracked(repo *git.Repository, wt *git.Worktree, commit plumbing.Hash) error {
	c, err := repo.CommitObject(commit)
	if err != nil {
		return err
	}
	tree, err := c.Tree()
	if err != nil {
		return err
	}
	idx, err := repo.Storer.Index()
	if err != nil {
		return err
	}
	st, err := wt.Status()
	if err != nil {
		return err
	}
	want := map[string]plumbing.Hash{}
	if err := tree.Files().ForEach(func(f *object.File) error {
		want[f.Name] = f.Hash
		return nil
	}); err != nil {
		return err
	}
	var files []string
	for _, e := range idx.Entries {
		hash, ok := want[e.Name]
		delete(want, e.Name)
		if s := st[e.Name]; !ok || hash != e.Hash || s != nil && s.Worktree != git.Unmodified {
			files = append(files, e.Name)
		}
	}
	for name := range want {
		files = append(files, name)
	}
	mode := git.HardReset
	if len(files) == 0 {
		mode = git.SoftReset // no files would mean all of them
	}
	return wt.Reset(&git.ResetOptions{Commit: commit, Mode: mode, Files: files})
}

// RewindToCommit creates a new branch (checkpoint-2, checkpoint-3, ...) pointing
// at commitHash and checks it out, preserving the previous branch on a side lane.
// Returns ErrDirtyWorktree if non-ignored uncommitted changes exist.
func RewindToCommit(root, commitHash string) (newBranch string, err error) {
	if root == "" {
		return "", errors.New("empty repository root")
	}
	unlock := lockRepo(root)
	defer unlock()
	repo, err := openRepo(root)
	if err != nil {
		return "", err
	}
	wt, err := repo.Worktree()
	if err != nil {
		return "", err
	}
	dirty, err := isWorktreeDirty(root, wt)
	if err != nil {
		return "", err
	}
	if dirty {
		return "", ErrDirtyWorktree
	}
	targetHash := plumbing.NewHash(commitHash)
	if _, err := repo.CommitObject(targetHash); err != nil {
		return "", fmt.Errorf("commit not found: %w", err)
	}

	existing := make(map[string]bool)
	if bIter, err := repo.Branches(); err == nil {
		_ = bIter.ForEach(func(ref *plumbing.Reference) error {
			existing[ref.Name().Short()] = true
			return nil
		})
	}
	for n := 2; ; n++ {
		cand := fmt.Sprintf("checkpoint-%d", n)
		if !existing[cand] {
			newBranch = cand
			break
		}
	}

	branchRef := plumbing.NewBranchReferenceName(newBranch)
	if err := wt.Checkout(&git.CheckoutOptions{
		Hash:   targetHash,
		Branch: branchRef,
		Create: true,
		Force:  false,
	}); err != nil {
		return "", fmt.Errorf("rewind checkout: %w", err)
	}
	_ = savePendingMerge(root, nil)
	return newBranch, nil
}

// SwitchBranch checks out an existing local branch if the working tree is clean.
func SwitchBranch(root, name string) error {
	if root == "" {
		return errors.New("empty repository root")
	}
	unlock := lockRepo(root)
	defer unlock()
	repo, err := openRepo(root)
	if err != nil {
		return err
	}
	wt, err := repo.Worktree()
	if err != nil {
		return err
	}
	dirty, err := isWorktreeDirty(root, wt)
	if err != nil {
		return err
	}
	if dirty {
		return ErrDirtyWorktree
	}
	if err := wt.Checkout(&git.CheckoutOptions{
		Branch: plumbing.NewBranchReferenceName(name),
		Create: false,
		Force:  false,
	}); err != nil {
		return fmt.Errorf("switch branch: %w", err)
	}
	return nil
}

func validateBranchName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", errors.New("branch name cannot be empty")
	}
	if strings.HasPrefix(name, "-") || strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".") ||
		strings.HasSuffix(name, "/") || strings.HasSuffix(name, ".lock") ||
		strings.Contains(name, "..") || strings.Contains(name, "//") || strings.Contains(name, "@{") ||
		strings.ContainsAny(name, " \t\r\n~^:?*[\\") {
		return "", fmt.Errorf("invalid branch name %q", name)
	}
	return name, nil
}

// CreateBranch creates a new local branch at HEAD and switches to it (preserving working tree).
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
	if pm, _ := loadPendingMergeUnlocked(root); pm != nil && len(pm.Conflicts) > 0 {
		return ErrUnresolvedConflicts
	}
	head, err := repo.Head()
	if err != nil {
		return err
	}
	branchRef := plumbing.NewBranchReferenceName(cleanName)
	if _, err := repo.Reference(branchRef, false); err == nil {
		return fmt.Errorf("branch %q already exists", cleanName)
	}
	if err := repo.Storer.SetReference(plumbing.NewHashReference(branchRef, head.Hash())); err != nil {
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
	return repo.Storer.RemoveReference(plumbing.NewBranchReferenceName(name))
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
