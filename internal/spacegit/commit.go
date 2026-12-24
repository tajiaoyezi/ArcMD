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

// CommitAll stages all non-ignored working tree changes and creates a commit.
// If a PendingMerge exists with zero unresolved conflicts, it writes a two-parent
// merge commit and clears .git/arcmd-merge.json.
func CommitAll(root, title, body, authorName, authorEmail string) (CommitNode, error) {
	if root == "" {
		return CommitNode{}, errors.New("empty repository root")
	}
	unlock := lockRepo(root)
	defer unlock()

	if err := unfinished(root); err != nil {
		return CommitNode{}, err
	}
	repo, wt, err := openTree(root)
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
	head, err := repo.Head()
	if err != nil && !errors.Is(err, plumbing.ErrReferenceNotFound) {
		return CommitNode{}, err
	}
	if pm != nil {
		// Another program may have committed meanwhile, on top of what the
		// merge began with.
		if head == nil || countBeyond(repo, plumbing.NewHash(pm.LocalHash), reachable(repo, root+"\x00head", []plumbing.Hash{head.Hash()})) > 0 {
			return CommitNode{}, ErrMergeHeadMoved
		}
		refreshTables(root, repo, pm.Tables, nil)
	}

	if err := stageAll(root, repo, wt); err != nil {
		return CommitNode{}, err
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

	var before []plumbing.Hash
	if head != nil {
		before = append(before, head.Hash())
	}
	if pm != nil {
		before = append(before, plumbing.NewHash(pm.RemoteHash))
	}
	hash, err := writeCommit(repo, msg, sig, before)
	if err != nil {
		return CommitNode{}, err
	}
	if pm != nil {
		_ = savePendingMerge(root, nil)
	}
	var parents []string
	for _, p := range before {
		parents = append(parents, p.String())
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

// writeCommit builds a commit object from the current index tree and updates the
// active branch (or detached HEAD) reference to point at it. Unless it is a
// merge it has to change something.
func writeCommit(repo *git.Repository, message string, sig *object.Signature, parents []plumbing.Hash) (plumbing.Hash, error) {
	idx, err := repo.Storer.Index()
	if err != nil {
		return plumbing.ZeroHash, err
	}
	treeHash, err := buildTreeFromIndex(repo.Storer, idx.Entries)
	if err != nil {
		return plumbing.ZeroHash, err
	}
	switch len(parents) {
	case 0:
		if len(idx.Entries) == 0 {
			return plumbing.ZeroHash, ErrNothingToCommit
		}
	case 1:
		if before, err := repo.CommitObject(parents[0]); err != nil {
			return plumbing.ZeroHash, err
		} else if before.TreeHash == treeHash {
			return plumbing.ZeroHash, ErrNothingToCommit
		}
	}
	// These end a name in a commit.
	plain := strings.NewReplacer("<", "", ">", "", "\n", "")
	by := object.Signature{Name: plain.Replace(sig.Name), Email: plain.Replace(sig.Email), When: sig.When}
	commit := &object.Commit{
		Author:       by,
		Committer:    by,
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
	return pm.decide(root, filepath.ToSlash(rel))
}

// decide takes rel off the conflicts and returns those that are left.
func (pm *PendingMerge) decide(root, rel string) ([]MergeConflict, error) {
	left := slices.DeleteFunc(slices.Clone(pm.Conflicts), func(cf MergeConflict) bool { return filepath.ToSlash(cf.Path) == rel })
	if len(left) < len(pm.Conflicts) {
		pm.Resolved = append(pm.Resolved, rel)
	}
	pm.Conflicts = left
	return slices.Clone(left), savePendingMerge(root, pm)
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
	rel = filepath.ToSlash(rel)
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
		ch, err := replaceKept(root, repo, rel, remote[rel], local[rel].Hash, keep)
		if err != nil {
			return nil, err
		}
		pm.wrote(ch)
	}
	return pm.decide(root, rel)
}

// wrote remembers what the merge made of a file.
func (pm *PendingMerge) wrote(ch fileChange) {
	pm.WrittenPaths = append(pm.WrittenPaths, ch.rel)
	if !ch.to.Hash.IsZero() {
		if pm.Written == nil {
			pm.Written = map[string]string{}
		}
		pm.Written[ch.rel] = ch.to.Hash.String()
	}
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
	repo, wt, err := openTree(root)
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
	st, err := workingStatus(root, repo, wt)
	if err != nil {
		return err
	}
	var changes []fileChange
	for rel, s := range st {
		to, had := before[rel]
		ofMerge := slices.Contains(pm.WrittenPaths, rel)
		switch {
		case s.Worktree == git.Unmodified && s.Staging == git.Unmodified, to.Mode == filemode.Submodule:
			continue
		case !ofMerge && (isIgnoredPath(rel) || !had && !slices.Contains(pm.Resolved, rel)):
			continue
		}
		ch, err := replaceKept(root, repo, rel, to, plumbing.NewHash(pm.Written[rel]), keep)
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

	if _, err := resolveRepoPath(root, rel); err != nil {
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
	rel = filepath.ToSlash(rel)
	ch, err := changeOf(rel, object.TreeEntry{Mode: head[rel].Mode}, head[rel])
	if err != nil {
		return err
	}
	if was != nil {
		ch.from.Hash = plumbing.ComputeHash(plumbing.BlobObject, was)
	}
	if err := ch.apply(root, repo); err != nil {
		return err
	}
	return indexChanges(repo, []fileChange{ch})
}
