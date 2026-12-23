package spacegit

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"

	"github.com/Ciao1019/ArcMD/internal/fsutil"
	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/format/index"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// InTheWayError tells of a file that another version would replace although no
// commit has it, nor would one take it: .gitignore lists it, or its name
// differs only in case from the one Git knows.
type InTheWayError struct{ Path string }

func (e *InTheWayError) Error() string {
	return fmt.Sprintf("%q is in the way, and no commit has it", e.Path)
}

// fileChange takes a file from one version to another. An entry without a hash
// stands for no file.
type fileChange struct {
	rel, dst string
	from, to object.TreeEntry
	made     bool        // the file did not hold to before apply
	written  os.FileInfo // the file as apply left it
}

// apply makes the file hold ch.to, as long as it holds ch.from. What a save, a
// sync or another program wrote there since is in no commit, and the answer
// then is ErrDirtyWorktree.
func (ch *fileChange) apply(root string, repo *git.Repository) error {
	var data []byte
	if !ch.to.Hash.IsZero() {
		var err error
		if data, err = readBlob(repo, ch.to.Hash); err != nil {
			return err
		}
	}
	defer fsutil.Exclusive()()
	now, err := hashFile(ch.dst)
	switch {
	case err != nil:
		return err
	case now != ch.to.Hash && now != ch.from.Hash:
		return ErrDirtyWorktree
	case now == ch.to.Hash && (now.IsZero() || ch.from.Hash.IsZero() || ch.from.Mode == ch.to.Mode):
		return nil
	}
	ch.made = true
	if !ch.to.Hash.IsZero() {
		if err := writeEntry(ch.dst, ch.from, ch.to, data); err != nil {
			return err
		}
		ch.written, _ = os.Lstat(ch.dst)
		return nil
	}
	if err := os.Remove(ch.dst); err != nil {
		return err
	}
	// Git knows no empty folders.
	for dir := filepath.Dir(ch.dst); dir != filepath.Clean(root) && os.Remove(dir) == nil; {
		dir = filepath.Dir(dir)
	}
	return nil
}

// writeEntry does not wait for the disk: the repository has the content.
func writeEntry(dst string, from, to object.TreeEntry, data []byte) error {
	if to.Mode == filemode.Symlink {
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		if err := os.Remove(dst); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := os.Symlink(string(data), dst); err == nil || runtime.GOOS != "windows" {
			return err
		}
		// Windows may not allow links. A file with their target then stands in
		// for them, as with Git itself.
	}
	perm := os.FileMode(0o644)
	if to.Mode == filemode.Executable {
		perm = 0o755
	}
	if err := fsutil.WriteFileAtomicNoSync(dst, data, perm); err != nil {
		return err
	}
	if from.Mode != to.Mode && !from.Hash.IsZero() {
		return os.Chmod(dst, perm)
	}
	return nil
}

// hashFile returns the hash Git has for what is at path, zero for nothing.
func hashFile(path string) (plumbing.Hash, error) {
	info, err := os.Lstat(path)
	if err == nil && info.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(path)
		return plumbing.ComputeHash(plumbing.BlobObject, []byte(filepath.ToSlash(target))), err
	}
	data, err := os.ReadFile(path)
	switch {
	case fsutil.IsMissingFile(path, err):
		return plumbing.ZeroHash, nil
	case err != nil:
		return plumbing.ZeroHash, err
	}
	return plumbing.ComputeHash(plumbing.BlobObject, data), nil
}

func readBlob(repo *git.Repository, hash plumbing.Hash) ([]byte, error) {
	if hash.IsZero() {
		return nil, nil
	}
	blob, err := repo.BlobObject(hash)
	if err != nil {
		return nil, err
	}
	r, err := blob.Reader()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return io.ReadAll(r)
}

func writeBlob(repo *git.Repository, data []byte) (plumbing.Hash, error) {
	obj := repo.Storer.NewEncodedObject()
	obj.SetType(plumbing.BlobObject)
	w, err := obj.Writer()
	if err != nil {
		return plumbing.ZeroHash, err
	}
	if _, err := w.Write(data); err != nil {
		return plumbing.ZeroHash, err
	}
	if err := w.Close(); err != nil {
		return plumbing.ZeroHash, err
	}
	return repo.Storer.SetEncodedObject(obj)
}

// applyChanges makes all of changes or none. undo takes them back, except where
// somebody wrote since.
func applyChanges(root string, repo *git.Repository, wt *git.Worktree, changes []fileChange) (undo func(), err error) {
	var made []*fileChange
	undo = func() {
		for _, ch := range slices.Backward(made) {
			back := fileChange{dst: ch.dst, from: ch.to, to: ch.from}
			_ = back.apply(root, repo)
		}
	}
	// Files that go do so first. A folder may have to make way for a file, and
	// two names that differ only in case are one file on many disks.
	for _, stays := range []bool{false, true} {
		for i := range changes {
			ch := &changes[i]
			if ch.to.Hash.IsZero() == stays {
				continue
			}
			err := ch.apply(root, repo)
			if ch.made {
				made = append(made, ch)
			}
			if err == nil {
				continue
			}
			undo()
			if errors.Is(err, ErrDirtyWorktree) {
				if st, serr := wt.Status(); serr == nil && (st[ch.rel] == nil || st[ch.rel].Worktree == git.Unmodified) {
					err = &InTheWayError{ch.rel}
				}
			}
			return nil, err
		}
	}
	return undo, nil
}

// indexChanges has the index list the files as changed. With the size and the
// time of what was just written, the next status need not read it again.
func indexChanges(repo *git.Repository, changes []fileChange) error {
	idx, err := repo.Storer.Index()
	if err != nil {
		return err
	}
	changed := map[string]bool{}
	for _, ch := range changes {
		changed[ch.rel] = true
	}
	idx.Entries = slices.DeleteFunc(idx.Entries, func(e *index.Entry) bool { return changed[e.Name] })
	for _, ch := range changes {
		if ch.to.Hash.IsZero() {
			continue
		}
		e := &index.Entry{Name: ch.rel, Hash: ch.to.Hash, Mode: ch.to.Mode}
		if ch.written != nil {
			e.ModifiedAt, e.Size = ch.written.ModTime(), uint32(ch.written.Size())
		}
		idx.Entries = append(idx.Entries, e)
	}
	return repo.Storer.SetIndex(idx)
}

// treeFiles lists the files of a tree by their paths.
func treeFiles(tree *object.Tree) (map[string]object.TreeEntry, error) {
	files := map[string]object.TreeEntry{}
	if tree == nil {
		return files, nil
	}
	walk := object.NewTreeWalker(tree, true, nil)
	defer walk.Close()
	for {
		name, e, err := walk.Next()
		switch {
		case errors.Is(err, io.EOF):
			return files, nil
		case err != nil:
			return nil, err
		case e.Mode != filemode.Dir:
			files[name] = e
		}
	}
}

func commitFiles(repo *git.Repository, commit plumbing.Hash) (map[string]object.TreeEntry, error) {
	c, err := repo.CommitObject(commit)
	if err != nil {
		return nil, err
	}
	tree, err := c.Tree()
	if err != nil {
		return nil, err
	}
	return treeFiles(tree)
}

// allPaths lists the paths of every version, sorted.
func allPaths(versions ...map[string]object.TreeEntry) []string {
	all := map[string]object.TreeEntry{}
	for _, v := range versions {
		maps.Copy(all, v)
	}
	return slices.Sorted(maps.Keys(all))
}

// moveTo changes the space from the version at HEAD to commit, which becomes
// the end of branch and the branch the current one. It does all of it or
// nothing, and files Git does not track stay. go-git's own reset would remove
// those, the version history in .arcmd among them.
func moveTo(root string, repo *git.Repository, wt *git.Worktree, branch plumbing.ReferenceName, commit plumbing.Hash) error {
	head, err := repo.Reference(plumbing.HEAD, false)
	if err != nil {
		return err
	}
	at, err := repo.Head()
	if err != nil {
		return err
	}
	from, err := commitFiles(repo, at.Hash())
	if err != nil {
		return err
	}
	to, err := commitFiles(repo, commit)
	if err != nil {
		return err
	}
	var changes []fileChange
	var rest []string // left to go-git
	for _, rel := range allPaths(from, to) {
		a, b := from[rel], to[rel]
		switch {
		case a == b:
		case isIgnoredPath(rel), a.Mode == filemode.Submodule, b.Mode == filemode.Submodule:
			rest = append(rest, rel)
		default:
			dst, err := resolveRepoPath(root, rel)
			if err != nil {
				return fmt.Errorf("unsafe path %q: %w", rel, err)
			}
			changes = append(changes, fileChange{rel: rel, dst: dst, from: a, to: b})
		}
	}
	undo, err := applyChanges(root, repo, wt, changes)
	if err != nil {
		return err
	}
	was, _ := repo.Reference(branch, false)
	if err = repo.Storer.SetReference(plumbing.NewHashReference(branch, commit)); err == nil {
		err = repo.Storer.SetReference(plumbing.NewSymbolicReference(plumbing.HEAD, branch))
	}
	if err == nil {
		err = indexChanges(repo, changes)
	}
	if err == nil && len(rest) > 0 {
		err = wt.Reset(&git.ResetOptions{Commit: commit, Mode: git.HardReset, Files: rest})
	}
	if err == nil {
		return nil
	}
	if was != nil {
		_ = repo.Storer.SetReference(was)
	} else {
		_ = repo.Storer.RemoveReference(branch)
	}
	_ = repo.Storer.SetReference(head)
	_ = wt.Reset(&git.ResetOptions{Commit: at.Hash(), Mode: git.MixedReset})
	undo()
	return err
}

// replaceKept takes the file at rel to the version to. keep copies what it
// holds first, unless known tells that it can be found elsewhere.
func replaceKept(root string, repo *git.Repository, rel string, to object.TreeEntry, known func(plumbing.Hash) bool, keep func(rel string) error) (fileChange, error) {
	ch := fileChange{rel: rel, to: to}
	var err error
	if ch.dst, err = resolveRepoPath(root, rel); err != nil {
		return ch, err
	}
	for {
		now, err := hashFile(ch.dst)
		if err != nil {
			return ch, err
		}
		if !now.IsZero() && now != to.Hash && !known(now) {
			if err := keep(rel); err != nil && !errors.Is(err, os.ErrNotExist) {
				return ch, err
			}
		}
		ch.from = object.TreeEntry{Mode: to.Mode, Hash: now}
		// Whoever wrote in between gets a copy as well.
		if err := ch.apply(root, repo); !errors.Is(err, ErrDirtyWorktree) {
			return ch, err
		}
	}
}
