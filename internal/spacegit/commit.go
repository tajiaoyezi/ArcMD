package spacegit

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// ErrNothingToCommit is returned when CommitAll finds no staged or unstaged changes.
var ErrNothingToCommit = errors.New("nothing to commit")

// ErrUnresolvedConflicts is returned when attempting to commit while merge conflicts remain.
var ErrUnresolvedConflicts = errors.New("unresolved merge conflicts remain")

// ErrMergeHeadMoved is returned if HEAD moved away from PendingMerge.LocalHash before completing merge.
var ErrMergeHeadMoved = errors.New("HEAD moved since merge started; abort merge first")

func stageAllFiles(root string, wt *git.Worktree) error {
	st, err := wt.Status()
	if err != nil {
		return err
	}
	for rawPath, fs := range st {
		rel := filepath.ToSlash(rawPath)
		if isIgnoredPath(rel) {
			continue
		}
		if fs.Worktree == git.Unmodified {
			continue
		}
		if fs.Worktree == git.Deleted {
			if _, err := wt.Remove(rel); err != nil {
				return err
			}
			continue
		}
		if _, err := wt.Add(rel); err != nil {
			return err
		}
	}
	return nil
}

// CommitAll stages all non-ignored working tree changes and creates a commit.
// If a PendingMerge exists with zero unresolved conflicts, it writes a two-parent
// merge commit and clears .git/arcmd-merge.json.
func CommitAll(root, title, body, authorName, authorEmail string) (CommitNode, error) {
	if root == "" {
		return CommitNode{}, errors.New("empty repository root")
	}
	unlock := lockRepo(root)
	defer unlock()

	repo, err := openRepo(root)
	if err != nil {
		return CommitNode{}, err
	}
	wt, err := repo.Worktree()
	if err != nil {
		return CommitNode{}, err
	}
	pm, err := loadPendingMergeUnlocked(root)
	if err != nil {
		return CommitNode{}, err
	}
	if pm != nil && len(pm.Conflicts) > 0 {
		return CommitNode{}, ErrUnresolvedConflicts
	}
	if pm != nil {
		head, herr := repo.Head()
		if herr != nil || head == nil || head.Hash().String() != pm.LocalHash {
			return CommitNode{}, ErrMergeHeadMoved
		}
		refreshTables(root, repo, pm.Tables)
	}

	if err := stageAllFiles(root, wt); err != nil {
		return CommitNode{}, err
	}

	// Ensure there is something to commit unless completing a merge.
	if pm == nil {
		st, err := wt.Status()
		if err != nil {
			return CommitNode{}, err
		}
		hasStaged := false
		for rawPath, fs := range st {
			if isIgnoredPath(rawPath) {
				continue
			}
			if fs.Staging != git.Unmodified {
				hasStaged = true
				break
			}
		}
		if !hasStaged {
			return CommitNode{}, ErrNothingToCommit
		}
	}

	title = strings.TrimSpace(title)
	if title == "" {
		if pm != nil {
			title = fmt.Sprintf("合并 %s", pm.RemoteBranch)
		} else {
			title = "更新文档"
		}
	}
	msg := title
	if b := strings.TrimSpace(body); b != "" {
		msg = title + "\n\n" + b
	}

	defName, defEmail := authorFromRepo(repo)
	if strings.TrimSpace(authorName) == "" {
		authorName = defName
	}
	if strings.TrimSpace(authorEmail) == "" {
		authorEmail = defEmail
	}
	now := time.Now()
	sig := &object.Signature{Name: authorName, Email: authorEmail, When: now}

	var hash plumbing.Hash
	var parents []string
	if pm != nil {
		localHash := plumbing.NewHash(pm.LocalHash)
		remoteHash := plumbing.NewHash(pm.RemoteHash)
		hash, err = writeCommitWithParents(repo, msg, sig, []plumbing.Hash{localHash, remoteHash})
		if err != nil {
			return CommitNode{}, err
		}
		parents = []string{localHash.String(), remoteHash.String()}
		_ = savePendingMerge(root, nil)
	} else {
		hash, err = wt.Commit(msg, &git.CommitOptions{
			Author:    sig,
			Committer: sig,
		})
		if err != nil {
			return CommitNode{}, err
		}
		if c, err := repo.CommitObject(hash); err == nil {
			for _, ph := range c.ParentHashes {
				parents = append(parents, ph.String())
			}
		}
	}

	h := hash.String()
	short := h
	if len(short) > 7 {
		short = short[:7]
	}
	return CommitNode{
		Hash:      h,
		ShortHash: short,
		Title:     title,
		Body:      strings.TrimSpace(body),
		Author:    authorName,
		When:      now,
		Parents:   parents,
		IsHead:    true,
		Reachable: true,
		IsMerge:   len(parents) > 1,
	}, nil
}

// writeCommitWithParents builds a commit object from the current index tree and
// updates the active branch (or detached HEAD) reference to point at it.
func writeCommitWithParents(repo *git.Repository, message string, sig *object.Signature, parents []plumbing.Hash) (plumbing.Hash, error) {
	idx, err := repo.Storer.Index()
	if err != nil {
		return plumbing.ZeroHash, err
	}
	treeHash, err := buildTreeFromIndex(repo.Storer, idx.Entries)
	if err != nil {
		return plumbing.ZeroHash, err
	}
	commit := &object.Commit{
		Author:       *sig,
		Committer:    *sig,
		Message:      message,
		TreeHash:     treeHash,
		ParentHashes: parents,
	}
	obj := repo.Storer.NewEncodedObject()
	if err := commit.Encode(obj); err != nil {
		return plumbing.ZeroHash, err
	}
	commitHash, err := repo.Storer.SetEncodedObject(obj)
	if err != nil {
		return plumbing.ZeroHash, err
	}
	headRef, err := repo.Reference(plumbing.HEAD, false)
	if err != nil {
		return plumbing.ZeroHash, err
	}
	targetName := plumbing.HEAD
	if headRef.Type() == plumbing.SymbolicReference {
		targetName = headRef.Target()
	}
	ref := plumbing.NewHashReference(targetName, commitHash)
	if err := repo.Storer.SetReference(ref); err != nil {
		return plumbing.ZeroHash, err
	}
	return commitHash, nil
}

// MarkConflictResolved removes rel from .git/arcmd-merge.json and returns the
// remaining unresolved conflicts slice directly to avoid UI reload races.
func MarkConflictResolved(root, rel string) ([]MergeConflict, error) {
	if root == "" {
		return nil, errors.New("empty repository root")
	}
	unlock := lockRepo(root)
	defer unlock()
	return markConflictResolvedUnlocked(root, rel)
}

func markConflictResolvedUnlocked(root, rel string) ([]MergeConflict, error) {
	pm, err := loadPendingMergeUnlocked(root)
	if err != nil {
		return nil, err
	}
	if pm == nil {
		return nil, nil
	}
	target := filepath.ToSlash(rel)
	var filtered []MergeConflict
	for _, cf := range pm.Conflicts {
		if filepath.ToSlash(cf.Path) != target {
			filtered = append(filtered, cf)
		}
	}
	if len(filtered) < len(pm.Conflicts) {
		pm.Resolved = append(pm.Resolved, target)
	}
	pm.Conflicts = filtered
	if err := savePendingMerge(root, pm); err != nil {
		return filtered, err
	}
	return append([]MergeConflict(nil), filtered...), nil
}

// ResolveBinaryConflict takes one side of a file whose sides cannot be merged
// and marks the conflict resolved. The local side is what the file holds by
// now. What was changed in it since the last commit goes to keep before the
// remote side replaces it.
func ResolveBinaryConflict(root, rel string, chooseRemote bool, keep func(rel string) error) ([]MergeConflict, error) {
	if root == "" {
		return nil, errors.New("empty repository root")
	}
	unlock := lockRepo(root)
	defer unlock()

	pm, err := loadPendingMergeUnlocked(root)
	if err != nil {
		return nil, err
	}
	if pm == nil {
		return nil, nil
	}
	if chooseRemote {
		repo, err := openRepo(root)
		if err != nil {
			return nil, err
		}
		local, err := commitFiles(repo, plumbing.NewHash(pm.LocalHash))
		if err != nil {
			return nil, err
		}
		remote, err := commitFiles(repo, plumbing.NewHash(pm.RemoteHash))
		if err != nil {
			return nil, err
		}
		rel := filepath.ToSlash(rel)
		committed := func(now plumbing.Hash) bool { return now == local[rel].Hash }
		if _, err := replaceKept(root, repo, rel, remote[rel], committed, keep); err != nil {
			return nil, err
		}
	}
	return markConflictResolvedUnlocked(root, rel)
}

// AbortMerge takes the documents back to the last commit, which is what they
// were before the pull, and forgets the merge. What was written into them since
// goes to keep first. New documents stay.
func AbortMerge(root string, keep func(rel string) error) error {
	if root == "" {
		return errors.New("empty repository root")
	}
	unlock := lockRepo(root)
	defer unlock()

	pm, err := loadPendingMergeUnlocked(root)
	if err != nil {
		return err
	}
	if pm == nil {
		return nil
	}
	repo, err := openRepo(root)
	if err != nil {
		return err
	}
	wt, err := repo.Worktree()
	if err != nil {
		return err
	}
	head, err := repo.Head()
	if err != nil {
		return err
	}
	before, err := commitFiles(repo, head.Hash())
	if err != nil {
		return err
	}
	st, err := wt.Status()
	if err != nil {
		return err
	}
	var changes []fileChange
	for rel, s := range st {
		rel = filepath.ToSlash(rel)
		to, had := before[rel]
		switch {
		case s.Worktree == git.Unmodified && s.Staging == git.Unmodified, isIgnoredPath(rel), to.Mode == filemode.Submodule:
			continue
		case !had && !slices.Contains(pm.WrittenPaths, rel):
			continue
		}
		merged := func(now plumbing.Hash) bool { return now.String() == pm.Written[rel] }
		ch, err := replaceKept(root, repo, rel, to, merged, keep)
		if err != nil {
			return err
		}
		changes = append(changes, ch)
	}
	if err := wt.Reset(&git.ResetOptions{Commit: head.Hash(), Mode: git.MixedReset}); err != nil {
		return err
	}
	if err := indexChanges(repo, changes); err != nil {
		return err
	}
	return savePendingMerge(root, nil)
}

// DiscardFile reverts rel in the working tree (and index) back to HEAD, or
// deletes rel if it is untracked / newly added since HEAD. was is what the
// caller has a copy of, nil for no file: a file that holds something else by
// now is left alone, and the answer is ErrDirtyWorktree.
func DiscardFile(root, rel string, was []byte) error {
	if root == "" {
		return errors.New("empty repository root")
	}
	unlock := lockRepo(root)
	defer unlock()

	dst, err := resolveRepoPath(root, rel)
	if err != nil {
		return err
	}
	repo, err := openRepo(root)
	if err != nil {
		return err
	}
	head := map[string]object.TreeEntry{}
	if ref, err := repo.Head(); err == nil {
		if head, err = commitFiles(repo, ref.Hash()); err != nil {
			return err
		}
	}
	ch := fileChange{rel: filepath.ToSlash(rel), dst: dst}
	ch.to = head[ch.rel]
	ch.from.Mode = ch.to.Mode
	if was != nil {
		ch.from.Hash = plumbing.ComputeHash(plumbing.BlobObject, was)
	}
	if err := ch.apply(root, repo); err != nil {
		return err
	}
	return indexChanges(repo, []fileChange{ch})
}
