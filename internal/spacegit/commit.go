package spacegit

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Ciao1019/ArcMD/internal/fsutil"
	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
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
		refreshTables(root, pm.Tables)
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

// ResolveBinaryConflict resolves a binary (or whole-file) conflict by writing
// either the local commit tree version or remote commit tree version to disk
// and marking the conflict resolved.
func ResolveBinaryConflict(root, rel string, chooseRemote bool) ([]MergeConflict, error) {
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
	dst, err := resolveRepoPath(root, rel)
	if err != nil {
		return nil, err
	}
	repo, err := openRepo(root)
	if err != nil {
		return nil, err
	}
	targetHash := plumbing.NewHash(pm.LocalHash)
	if chooseRemote {
		targetHash = plumbing.NewHash(pm.RemoteHash)
	}
	commit, err := repo.CommitObject(targetHash)
	if err != nil {
		return nil, err
	}
	tr, err := commit.Tree()
	if err != nil {
		return nil, err
	}
	data, exists, err := readTreeFile(tr, rel)
	if err != nil {
		return nil, err
	}
	if !exists {
		if err := os.Remove(dst); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	} else {
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return nil, err
		}
		if err := fsutil.WriteFileAtomic(dst, data, 0o644); err != nil {
			return nil, err
		}
	}
	return markConflictResolvedUnlocked(root, rel)
}

// AbortMerge rolls back any files written during Pull back to PendingMerge.LocalHash
// and clears .git/arcmd-merge.json so the working tree returns to a clean pre-merge state.
func AbortMerge(root string) error {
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
	if repo, rerr := openRepo(root); rerr == nil {
		localHash := plumbing.NewHash(pm.LocalHash)
		var localTree *object.Tree
		if lc, cerr := repo.CommitObject(localHash); cerr == nil {
			localTree, _ = lc.Tree()
		}
		// Remove any newly introduced remote-only paths that were not in LocalHash.
		for _, rel := range pm.WrittenPaths {
			_, existedInLocal, _ := readTreeFile(localTree, rel)
			if !existedInLocal {
				if dst, perr := resolveRepoPath(root, rel); perr == nil {
					_ = os.Remove(dst)
				}
			}
		}
		if wt, werr := repo.Worktree(); werr == nil && !localHash.IsZero() {
			if err := resetTracked(repo, wt, localHash); err != nil {
				return err
			}
		}
	}
	return savePendingMerge(root, nil)
}

// DiscardFile reverts rel in the working tree (and index) back to HEAD, or
// deletes rel if it is untracked / newly added since HEAD.
func DiscardFile(root, rel string) error {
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
	wt, err := repo.Worktree()
	if err != nil {
		return err
	}
	rel = filepath.ToSlash(rel)
	var headTree *object.Tree
	if head, herr := repo.Head(); herr == nil && head != nil {
		if c, cerr := repo.CommitObject(head.Hash()); cerr == nil {
			headTree, _ = c.Tree()
		}
	}
	data, inHead, err := readTreeFile(headTree, rel)
	if err != nil {
		return err
	}
	if !inHead {
		_, _ = wt.Remove(rel)
		if rerr := os.Remove(dst); rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
			return rerr
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if err := fsutil.WriteFileAtomic(dst, data, 0o644); err != nil {
		return err
	}
	_, _ = wt.Add(rel)
	return nil
}
