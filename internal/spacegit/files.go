package spacegit

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/Ciao1019/ArcMD/internal/fsutil"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/format/index"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// InTheWayError tells of what is at a path where another version has something
// else.
type InTheWayError struct {
	Path string
	Is   InTheWay
}

// InTheWay is what is in the way.
type InTheWay int

const (
	// NotCommitted is a file no commit has, nor would one take it: .gitignore
	// lists it, or its name differs only in case from the one Git knows.
	NotCommitted InTheWay = iota
	// IsFolder is a folder where the version has a file.
	IsFolder
	// IsNoFolder is a file or a link where the version has a folder.
	IsNoFolder
)

func (e *InTheWayError) Error() string {
	why := map[InTheWay]string{NotCommitted: "no commit has it", IsFolder: "it is a folder", IsNoFolder: "it is no folder"}
	return fmt.Sprintf("%q is in the way, %s", e.Path, why[e.Is])
}

// fileChange takes a file from one version to another. An entry without a hash
// stands for no file.
type fileChange struct {
	rel      string
	from, to object.TreeEntry
	gone     bool        // there is no file, and there is to be none
	made     bool        // the file did not hold to before
	written  os.FileInfo // the file when it held to
}

// changeOf is the change of the file rel to another version. Nothing is written
// under a name this system does not have.
func changeOf(rel string, from, to object.TreeEntry) (fileChange, error) {
	if !staysOutside(rel) || !to.Hash.IsZero() && !systemHolds(rel) {
		return fileChange{}, &NameError{rel}
	}
	return fileChange{rel: rel, from: from, to: to}, nil
}

// apply makes the file hold ch.to, as long as it holds ch.from. What a save, a
// sync or another program wrote there since is in no commit, and the answer
// then is ErrDirtyWorktree.
func (ch *fileChange) apply(root string, repo *git.Repository) error {
	from, to := ch.from, ch.to
	if ch.gone || !systemHolds(ch.rel) {
		return nil // it is to go, and is not there
	}
	dst, err := treePath(root, ch.rel)
	if err != nil {
		return err
	}
	// A submodule is a folder with a repository of its own. Only the folder is
	// made and, once it is empty, removed.
	if to.Mode == filemode.Submodule {
		ch.made = true
		return os.MkdirAll(dst, 0o755)
	}
	if from.Mode == filemode.Submodule {
		ch.made, from = true, object.TreeEntry{}
		if info, err := os.Lstat(dst); err == nil && info.IsDir() {
			_ = os.Remove(dst)
		}
		if to.Hash.IsZero() {
			return nil
		}
	}
	data, err := readBlob(repo, to.Hash)
	if err != nil {
		return err
	}
	defer fsutil.Exclusive()()
	now, err := readDisk(dst)
	switch {
	case errors.Is(err, errFolder):
		if os.Remove(dst) != nil {
			return &InTheWayError{ch.rel, IsFolder}
		}
		now = &diskFile{}
	case err != nil:
		return err
	}
	switch {
	case !now.holds(to.Hash) && !now.holds(from.Hash):
		return ErrDirtyWorktree
	case now.holds(to.Hash) && (to.Hash.IsZero() || from.Hash.IsZero() || from.Mode == to.Mode):
		ch.written = now.info
		return nil
	}
	ch.made = true
	if !to.Hash.IsZero() {
		if now.holds(from.Hash) && now.hash != from.Hash {
			data = withCRLF(data)
		}
		if err := writeEntry(dst, from, to, data); err != nil {
			return err
		}
		ch.written, _ = os.Lstat(dst)
		return nil
	}
	if err := os.Remove(dst); err != nil {
		return err
	}
	// Git knows no empty folders.
	for dir := filepath.Dir(dst); dir != filepath.Clean(root) && os.Remove(dir) == nil; {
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

var errFolder = errors.New("a folder is there")

// diskFile is what is at a path now, a file of zero hash when nothing is.
type diskFile struct {
	info os.FileInfo // from before data was read
	data []byte      // the target of a link
	hash plumbing.Hash
}

func readDisk(path string) (*diskFile, error) {
	f := &diskFile{}
	info, err := os.Lstat(path)
	switch {
	case err != nil:
	case info.IsDir():
		return nil, errFolder
	case info.Mode()&os.ModeSymlink != 0:
		var target string
		target, err = os.Readlink(path)
		f.data = []byte(filepath.ToSlash(target))
	default:
		f.data, err = os.ReadFile(path)
	}
	switch {
	case fsutil.IsMissingFile(path, err):
		return &diskFile{}, nil
	case err != nil:
		return nil, err
	}
	f.info, f.hash = info, plumbing.ComputeHash(plumbing.BlobObject, f.data)
	return f, nil
}

var lf, crlf = []byte("\n"), []byte("\r\n")

// holds tells whether the file is the one a version has under that hash. Git
// on Windows usually gives documents the line endings of Windows when it writes
// them, and they still count as the same.
func (f *diskFile) holds(hash plumbing.Hash) bool {
	return f.hash == hash || !hash.IsZero() && isText(f.data) && bytes.Contains(f.data, crlf) &&
		plumbing.ComputeHash(plumbing.BlobObject, withLF(f.data)) == hash
}

// SameFile reports whether a file with data has not changed since the version
// was, whatever line endings Git wrote it with.
func SameFile(was, data []byte) bool {
	return bytes.Equal(was, data) || isText(data) && bytes.Contains(data, crlf) && bytes.Equal(was, withLF(data))
}

// is tells whether the file is that of a version, as far as files here show
// their modes.
func (f *diskFile) is(e object.TreeEntry, modes bool) bool {
	mode, err := filemode.NewFromOSFileMode(f.info.Mode())
	return f.holds(e.Hash) && (!modes || err == nil && mode == e.Mode)
}

// store puts the file into the repository, where it takes the place of old,
// and returns its entry.
func (f *diskFile) store(repo *git.Repository, old object.TreeEntry, modes bool) (object.TreeEntry, error) {
	data := f.data
	mode, err := filemode.NewFromOSFileMode(f.info.Mode())
	if err != nil {
		return object.TreeEntry{}, err
	}
	switch {
	case modes, mode == filemode.Symlink:
	case !old.Hash.IsZero():
		mode = old.Mode
	case mode == filemode.Executable:
		mode = filemode.Regular // there, all files look like that
	}
	if isText(data) && bytes.Contains(data, crlf) {
		was, err := readBlob(repo, old.Hash)
		if err != nil {
			return object.TreeEntry{}, err
		}
		plain := withLF(data)
		known := plumbing.ComputeHash(plumbing.BlobObject, plain) // of a renamed document
		// Else every line would count as changed.
		if bytes.Contains(was, lf) && !bytes.Contains(was, crlf) || old.Hash.IsZero() && repo.Storer.HasEncodedObject(known) == nil {
			data = plain
		}
	}
	hash, err := writeBlob(repo, data)
	return object.TreeEntry{Mode: mode, Hash: hash}, err
}

// tellsModes says whether files here show who may run them. Windows has nothing
// like that, nor have some disks, for which Git then sets core.fileMode.
func tellsModes(repo *git.Repository) bool {
	cfg, err := repo.Config()
	return runtime.GOOS != "windows" && (err != nil || !strings.EqualFold(cfg.Raw.Section("core").Option("filemode"), "false"))
}

// isText keeps the line endings of everything else as they are. It goes by the
// rule of Git, which takes a text in any of the older encodings for one too.
func isText(data []byte) bool {
	shown, hidden := 0, 0
	for i, c := range data {
		switch {
		case c == 0, c == '\r' && !bytes.HasPrefix(data[i+1:], lf):
			return false
		case c == '\r', c == '\n':
		case c < ' ' && !strings.ContainsRune("\b\t\f\x1b", rune(c)), c == 127:
			hidden++
		default:
			shown++
		}
	}
	return shown/128 >= hidden
}

func withLF(data []byte) []byte { return bytes.ReplaceAll(data, crlf, lf) }

func withCRLF(data []byte) []byte {
	if !isText(data) || bytes.Contains(data, crlf) {
		return data
	}
	return bytes.ReplaceAll(data, lf, crlf)
}

// workingStatus compares the files with the index and the index with HEAD, as
// far as this system can tell: Windows has no executable files and often no
// links, and what cannot be there is not taken for deleted. What a submodule
// holds, and which version of it the space goes with, is left to other Git
// programs. So is what is behind a junction, a folder to them and a link here.
func workingStatus(root string, repo *git.Repository, wt *git.Worktree) (git.Status, error) {
	// First, because the files that go through a program can be huge.
	if err := filtersHere(root, repo); err != nil {
		return nil, err
	}
	st, err := wt.Status()
	if err != nil {
		return nil, err
	}
	byUser := userFilters(root)
	for rel, s := range st {
		if s.Worktree == git.Untracked && (filtersAt(root, rel) || byUser(rel)) {
			return nil, ErrFilters
		}
	}
	idx, err := repo.Storer.Index()
	if err != nil {
		return nil, err
	}
	modes := tellsModes(repo)
	maps.DeleteFunc(st, func(rel string, s *git.FileStatus) bool {
		return s.Worktree == git.Untracked && (fsutil.IsTemp(rel) || isJunction(filepath.Join(root, rel)))
	})
	for _, e := range idx.Entries {
		if e.Mode == filemode.Submodule {
			maps.DeleteFunc(st, func(rel string, _ *git.FileStatus) bool { return strings.HasPrefix(rel, e.Name+"/") })
		}
		s := st[e.Name]
		switch {
		case s == nil, isIgnoredPath(e.Name):
		case e.Mode == filemode.Submodule, s.Worktree == git.Deleted && (!systemHolds(e.Name) || behindJunction(root, e.Name)):
			s.Worktree = git.Unmodified
		case s.Worktree == git.Modified:
			dst, err := resolveRepoPath(root, e.Name)
			if err != nil {
				continue
			}
			f, err := readDisk(dst)
			if err == nil && f.info != nil && f.is(object.TreeEntry{Mode: e.Mode, Hash: e.Hash}, modes) {
				s.Worktree = git.Unmodified
			}
		}
	}
	return st, nil
}

func behindJunction(root, rel string) bool {
	for dir := path.Dir(rel); dir != "."; dir = path.Dir(dir) {
		if isJunction(filepath.Join(root, dir)) {
			return true
		}
	}
	return false
}

// stageAll has the index list the files as they are now, without those Git
// shall ignore. It touches nothing but the index. go-git would delete what is
// at the path of a file that has gone, which may be the same document under a
// name of another case, or one just saved.
func stageAll(root string, repo *git.Repository, wt *git.Worktree) error {
	st, err := workingStatus(root, repo, wt)
	if err != nil {
		return err
	}
	idx, err := repo.Storer.Index()
	if err != nil {
		return err
	}
	listed := map[string]object.TreeEntry{}
	for _, e := range idx.Entries {
		if e.Stage != 0 { // one of the versions of an open conflict
			return ErrUnfinished
		}
		listed[e.Name] = object.TreeEntry{Mode: e.Mode, Hash: e.Hash}
	}
	head, err := lastTree(repo)
	if err != nil {
		return err
	}
	modes := tellsModes(repo)
	var changes []fileChange
	for rel, s := range st {
		if s.Worktree == git.Unmodified || isIgnoredPath(rel) {
			continue
		}
		ch := fileChange{rel: rel}
		if s.Worktree != git.Deleted {
			dst, err := resolveRepoPath(root, rel)
			if err != nil {
				return err
			}
			f, err := readDisk(dst)
			if err != nil {
				return fmt.Errorf("%s: %w", rel, err)
			}
			if f.info != nil {
				old, ok := listed[rel]
				if !ok {
					old = entryOf(head, rel)
				}
				if ch.to, err = f.store(repo, old, modes); err != nil {
					return err
				}
				ch.written = f.info
			}
		}
		changes = append(changes, ch)
	}
	return indexChanges(repo, changes)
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

// ErrSparse is returned when Git was told to leave some of the files out of the
// folder. ArcMD would take those for deleted.
var ErrSparse = errors.New("some files of this repository are left out of the folder")

// applyChanges makes all of changes or none. undo takes them back, except where
// somebody wrote since. What a repository has of ArcMD's own folder is changed
// where that can be done: the panel does not show it, so nobody could help.
func applyChanges(root string, repo *git.Repository, wt *git.Worktree, changes []fileChange) (undo func(), err error) {
	idx, err := repo.Storer.Index()
	if err != nil {
		return nil, err
	}
	if slices.ContainsFunc(idx.Entries, func(e *index.Entry) bool { return e.SkipWorktree }) {
		return nil, ErrSparse
	}
	var made []func()
	undo = func() {
		for _, back := range slices.Backward(made) {
			back()
		}
	}
	// Files that go do so first. A folder may have to make way for a file, and
	// two names that differ only in case are one file on many disks.
	for _, stays := range []bool{false, true} {
		if stays {
			made = append(made, renameFolders(root, repo, changes)...)
		}
		for i := range changes {
			ch := &changes[i]
			if ch.to.Hash.IsZero() == stays {
				continue
			}
			err := ch.apply(root, repo)
			made = append(made, func() {
				if ch.made {
					back := fileChange{rel: ch.rel, from: ch.to, to: ch.from}
					_ = back.apply(root, repo)
				}
			})
			if err == nil || isIgnoredPath(ch.rel) {
				continue
			}
			undo()
			if errors.Is(err, ErrDirtyWorktree) {
				if st, serr := workingStatus(root, repo, wt); serr == nil && (st[ch.rel] == nil || st[ch.rel].Worktree == git.Unmodified) {
					err = &InTheWayError{ch.rel, NotCommitted}
				}
			}
			return nil, err
		}
	}
	return undo, nil
}

// renameFolders gives folders on the disk the names they have in changes, once
// the files that go are gone. A folder whose name got another case is still
// there under the old one when it holds something else, a file that Git ignores
// for one, and Git would see new names for all that is written into it.
func renameFolders(root string, repo *git.Repository, changes []fileChange) (undo []func()) {
	was := map[string]string{}
	goes := map[string]bool{}
	for _, ch := range changes {
		if ch.to.Hash.IsZero() {
			goes[ch.rel] = true
			for dir := path.Dir(ch.rel); dir != "."; dir = path.Dir(dir) {
				was[strings.ToLower(dir)] = dir
			}
		}
	}
	renamed := map[string]string{}
	for _, ch := range changes {
		if ch.to.Hash.IsZero() {
			continue
		}
		for dir := path.Dir(ch.rel); dir != "."; dir = path.Dir(dir) {
			if old := was[strings.ToLower(dir)]; old != "" && old != dir {
				renamed[dir] = old
			}
		}
	}
	if len(renamed) == 0 {
		return nil
	}
	listed, err := repo.Storer.Index()
	if err != nil {
		return nil
	}
	// A folder comes before those in it.
	for _, dir := range slices.Sorted(maps.Keys(renamed)) {
		old := renamed[dir]
		if slices.ContainsFunc(listed.Entries, func(e *index.Entry) bool {
			return strings.HasPrefix(e.Name, old+"/") && !goes[e.Name]
		}) {
			continue
		}
		in, err := treePath(root, dir)
		if err != nil {
			continue
		}
		// The user may have given it another name, also this one.
		now := path.Base(vault.Spelling(root, dir))
		from := filepath.Join(filepath.Dir(in), now)
		if now != path.Base(dir) && os.Rename(from, in) == nil {
			undo = append(undo, func() { _ = os.Rename(in, from) })
		}
	}
	return undo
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
		// The index has no times before 1970, and would be left empty.
		if ch.written != nil && ch.written.ModTime().Unix() >= 0 {
			e.ModifiedAt, e.Size = ch.written.ModTime(), uint32(ch.written.Size())
		}
		idx.Entries = append(idx.Entries, e)
	}
	return repo.Storer.SetIndex(idx)
}

// indexVersion has the index list the files of a commit and nothing else.
func indexVersion(repo *git.Repository, commit plumbing.Hash) error {
	files, err := commitFiles(repo, commit)
	if err != nil {
		return err
	}
	idx, err := repo.Storer.Index()
	if err != nil {
		return err
	}
	idx.Entries = slices.DeleteFunc(idx.Entries, func(e *index.Entry) bool {
		is, ok := files[e.Name]
		if !ok || e.Stage != index.Merged || e.Hash != is.Hash || e.Mode != is.Mode {
			return true
		}
		delete(files, e.Name)
		return false
	})
	for rel, e := range files {
		idx.Entries = append(idx.Entries, &index.Entry{Name: rel, Hash: e.Hash, Mode: e.Mode})
	}
	return repo.Storer.SetIndex(idx)
}

// lastTree is what the last commit holds, nil before the first one.
func lastTree(repo *git.Repository) (*object.Tree, error) {
	head, err := repo.Head()
	if errors.Is(err, plumbing.ErrReferenceNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	c, err := repo.CommitObject(head.Hash())
	if err != nil {
		return nil, err
	}
	return c.Tree()
}

// commitFiles lists the files of a commit by their paths. go-git's own walk
// would leave out what follows a folder it cannot read, and those files would
// then count as deleted. It also refuses some names, but does not say whose.
func commitFiles(repo *git.Repository, commit plumbing.Hash) (map[string]object.TreeEntry, error) {
	c, err := repo.CommitObject(commit)
	if err != nil {
		return nil, err
	}
	files := map[string]object.TreeEntry{}
	var list func(tree plumbing.Hash, dir string) error
	list = func(hash plumbing.Hash, dir string) error {
		tree, err := repo.TreeObject(hash)
		if err != nil {
			return err
		}
		for _, e := range tree.Entries {
			if e.Mode != filemode.Dir {
				files[dir+e.Name] = e
			} else if err := list(e.Hash, dir+e.Name+"/"); err != nil {
				return err
			}
		}
		return nil
	}
	return files, list(c.TreeHash, "")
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
// the end of branch and the branch the current one. end is where the caller
// saw branch end, zero for a new one: what was committed on it since is not
// left behind. It does all of it or nothing, and files Git does not track stay.
// go-git's own reset would remove those, the version history in .arcmd among
// them. kept names the branch that was made for the version before, if HEAD was
// the only way to it.
func moveTo(root string, repo *git.Repository, wt *git.Worktree, branch plumbing.ReferenceName, end, commit plumbing.Hash) (kept string, err error) {
	head, err := repo.Reference(plumbing.HEAD, false)
	if err != nil {
		return "", err
	}
	from := map[string]object.TreeEntry{}
	at, err := repo.Head()
	switch {
	case err == nil:
		from, err = commitFiles(repo, at.Hash())
	case errors.Is(err, plumbing.ErrReferenceNotFound):
		err = nil // nothing is committed yet
	}
	if err != nil {
		return "", err
	}
	to, err := commitFiles(repo, commit)
	if err != nil {
		return "", err
	}
	if err := filtersIn(root, repo, to); err != nil {
		return "", err
	}
	listed, err := repo.Storer.Index()
	if err != nil {
		return "", err
	}
	var was *plumbing.Reference
	if !end.IsZero() {
		was = plumbing.NewHashReference(branch, end)
	}
	if err := stillAt(repo, branch, was); err != nil {
		return "", err
	}
	stays := staysIgnored(root, repo, at, commit, to)
	var changes []fileChange
	for _, rel := range allPaths(from, to) {
		if from[rel] == to[rel] {
			continue
		}
		ch, err := changeOf(rel, from[rel], to[rel])
		if err != nil {
			return "", err
		}
		ch.gone = ch.to.Hash.IsZero() && stays(rel)
		changes = append(changes, ch)
	}
	undo, err := applyChanges(root, repo, wt, changes)
	if err != nil {
		return "", err
	}
	if err := replaceRef(repo, was, plumbing.NewHashReference(branch, commit)); err != nil {
		undo()
		return "", err
	}
	// From here on the name of branch is taken, and it may lead to HEAD.
	if head.Type() == plumbing.HashReference {
		kept, err = keepStray(repo, head.Hash())
	}
	if err == nil {
		err = repo.Storer.SetReference(plumbing.NewSymbolicReference(plumbing.HEAD, branch))
	}
	if err == nil {
		err = indexChanges(repo, changes)
	}
	if err == nil {
		return kept, nil
	}
	if was != nil {
		_ = repo.Storer.SetReference(was)
	} else {
		_ = repo.Storer.RemoveReference(branch)
	}
	if kept != "" {
		_ = repo.Storer.RemoveReference(plumbing.NewBranchReferenceName(kept))
	}
	_ = repo.Storer.SetReference(head)
	_ = repo.Storer.SetIndex(listed)
	undo()
	return "", err
}

// staysIgnored tells which files that the version at has, and commit with the
// files to has not, stay in the folder all the same: those that are ignored
// there and were not when both began. They are the user's own, and were
// committed only as an older version, without the rule, was the current one.
func staysIgnored(root string, repo *git.Repository, at *plumbing.Reference, commit plumbing.Hash, to map[string]object.TreeEntry) func(rel string) bool {
	var began map[string]object.TreeEntry
	apart := at != nil
	rules := rulesOf(root, repo, func(rel string) []byte {
		data, _ := readBlob(repo, to[rel].Hash)
		return data
	})
	return func(rel string) bool {
		if !apart || !rules.ignored(rel, false) {
			return false
		}
		if began == nil {
			began = map[string]object.TreeEntry{}
			base := mergeBase(repo, at.Hash(), reachable(repo, root+"\x00to", []plumbing.Hash{commit}))
			if base != nil {
				if files, err := commitFiles(repo, base.Hash); err == nil {
					began = files
				}
				apart = base.Hash != commit
			}
		}
		_, had := began[rel]
		return apart && !had
	}
}

// ErrBranchMoved is returned when another Git program has committed while
// ArcMD was about to move the same branch.
var ErrBranchMoved = errors.New("another Git program has moved the branch")

// stillAt returns ErrBranchMoved unless name still is was, which is nil when
// there was none.
func stillAt(repo *git.Repository, name plumbing.ReferenceName, was *plumbing.Reference) error {
	now, err := repo.Storer.Reference(name)
	switch {
	case errors.Is(err, plumbing.ErrReferenceNotFound):
		now = nil
	case err != nil:
		return err
	}
	if (now == nil) != (was == nil) || now != nil && *now != *was {
		return ErrBranchMoved
	}
	return nil
}

// replaceRef puts ref in the place of was.
func replaceRef(repo *git.Repository, was, ref *plumbing.Reference) error {
	if err := stillAt(repo, ref.Name(), was); err != nil {
		return err
	}
	return repo.Storer.SetReference(ref)
}

// replaceKept takes the file at rel to the version to, as keptChange does.
func replaceKept(root string, repo *git.Repository, rel string, to object.TreeEntry, known plumbing.Hash, keep func(rel string) error) (fileChange, error) {
	for {
		ch, err := keptChange(root, repo, rel, to, known, keep)
		if err != nil {
			return ch, err
		}
		// What somebody wrote in between gets a copy as well.
		if err := ch.apply(root, repo); !errors.Is(err, ErrDirtyWorktree) {
			return ch, err
		}
	}
}

// keptChange is the change of the file at rel, whatever it holds, to the
// version to. keep copies what it holds first, unless that is known, which can
// be found elsewhere. The repository gets it as well, so that the change can be
// taken back.
func keptChange(root string, repo *git.Repository, rel string, to object.TreeEntry, known plumbing.Hash, keep func(rel string) error) (fileChange, error) {
	ch, err := changeOf(rel, object.TreeEntry{}, to)
	if err != nil {
		return ch, err
	}
	dst, err := treePath(root, rel)
	if err != nil {
		return ch, err
	}
	now, err := readDisk(dst)
	switch {
	case errors.Is(err, errFolder):
		return ch, nil // it goes with the files in it
	case err != nil || now.info == nil:
		return ch, err
	}
	if !now.holds(to.Hash) && (known.IsZero() || !now.holds(known)) {
		if err := keep(rel); err != nil && !errors.Is(err, os.ErrNotExist) {
			return ch, err
		}
	}
	mode, err := filemode.NewFromOSFileMode(now.info.Mode())
	if err == nil && repo.Storer.HasEncodedObject(now.hash) != nil {
		_, err = writeBlob(repo, now.data)
	}
	ch.from = object.TreeEntry{Mode: mode, Hash: now.hash}
	return ch, err
}
