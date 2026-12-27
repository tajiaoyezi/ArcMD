package spacegit

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/format/index"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/transport"
	"github.com/go-git/go-git/v5/plumbing/transport/client"
	"github.com/go-git/go-git/v5/plumbing/transport/file"
	"github.com/go-git/go-git/v5/storage"
)

// whileFetching is a remote at a folder that lets a test act in the middle of
// a fetch.
type whileFetching struct {
	transport.Transport
	bare string
	act  func()
}

func (w whileFetching) NewUploadPackSession(_ *transport.Endpoint, auth transport.AuthMethod) (transport.UploadPackSession, error) {
	w.act()
	ep, err := transport.NewEndpoint(w.bare)
	if err != nil {
		return nil, err
	}
	return w.Transport.NewUploadPackSession(ep, auth)
}

// readAll returns what the documents of a space hold.
func readAll(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	must(t, filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.Name() == ".git":
			return filepath.SkipDir
		case !d.IsDir():
			rel, _ := filepath.Rel(root, p)
			files[filepath.ToSlash(rel)] = readTestFile(t, root, rel)
		}
		return nil
	}))
	return files
}

func headOf(t *testing.T, root string) string {
	t.Helper()
	st, err := Status(root)
	must(t, err)
	return st.HeadHash
}

func TestPullKeepsWhatIsSavedDuringTheFetch(t *testing.T) {
	for _, diverged := range []bool{false, true} {
		a, b := remotePair(t)
		st, err := Status(a)
		must(t, err)
		writeTestFile(t, a, "new.md", "new\n")
		commitFile(t, a, "doc.md", "one\nremote\nthree\nfour\nfive\n", "Remote")
		push(t, a)
		if diverged {
			commitFile(t, b, "mine.md", "mine\n", "Local")
		}
		client.InstallProtocol("saving", whileFetching{file.DefaultClient, st.RemoteURL, func() {
			writeTestFile(t, b, "doc.md", "one\ntwo\nthree\nfour\nfive\nsaved\n")
		}})
		must(t, SetRemote(b, "origin", "saving://remote/notes"))
		if res, err := Pull(context.Background(), b, RemoteConfig{Name: "origin"}); !errors.Is(err, ErrDirtyWorktree) {
			t.Fatalf("diverged %v: pull: %+v, %v", diverged, res, err)
		}
		if got := readTestFile(t, b, "doc.md"); got != "one\ntwo\nthree\nfour\nfive\nsaved\n" {
			t.Fatalf("diverged %v: what was saved is gone: %q", diverged, got)
		}
		// Once it is committed, both come together.
		must(t, SetRemote(b, "origin", st.RemoteURL))
		commitFile(t, b, "doc.md", "one\ntwo\nthree\nfour\nfive\nsaved\n", "Saved")
		if res := pull(t, b); !res.AutoMerged {
			t.Fatalf("diverged %v: second pull: %+v", diverged, res)
		}
		if got := readTestFile(t, b, "doc.md"); got != "one\nremote\nthree\nfour\nfive\nsaved\n" {
			t.Fatalf("diverged %v: merged: %q", diverged, got)
		}
	}
	client.InstallProtocol("saving", nil)
}

// A change of version that meets a file nobody committed leaves everything as
// it was, the files it wrote before that one included.
func TestMovingToAnotherVersionIsAllOrNothing(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for rel, text := range map[string]string{"a.md": "a1\n", "b/gone.md": "gone\n", "m.md": "m1\n"} {
		writeTestFile(t, root, rel, text)
	}
	must(t, Init(root))
	first := headOf(t, root)
	must(t, os.RemoveAll(filepath.Join(root, "b")))
	writeTestFile(t, root, "a.md", "a2\n")
	writeTestFile(t, root, "new.md", "new\n")
	second := commitFile(t, root, "m.md", "m2\n", "Second")

	repo, err := openRepo(root)
	must(t, err)
	wt, err := repo.Worktree()
	must(t, err)
	main := plumbing.NewBranchReferenceName("main")
	back := plumbing.NewBranchReferenceName("back")

	for _, c := range []struct {
		what, rel, text string
		want            error
	}{
		{"a document edited", "m.md", "m2, then me\n", ErrDirtyWorktree},
		{"a document where one comes back", "b/gone.md", "me\n", ErrDirtyWorktree},
		{"a document that goes", "new.md", "new, then me\n", ErrDirtyWorktree},
	} {
		clean := readAll(t, root)
		writeTestFile(t, root, c.rel, c.text)
		before := readAll(t, root)
		if _, err := moveTo(root, repo, wt, back, plumbing.ZeroHash, plumbing.NewHash(first)); !errors.Is(err, c.want) {
			t.Fatalf("%s: %v", c.what, err)
		}
		if got := readAll(t, root); !maps.Equal(got, before) {
			t.Fatalf("%s: files are %v, were %v", c.what, got, before)
		}
		if head, err := repo.Head(); err != nil || head.Name() != main || head.Hash().String() != second {
			t.Fatalf("%s: head is %v, %v", c.what, head, err)
		}
		if _, err := repo.Reference(back, false); !errors.Is(err, plumbing.ErrReferenceNotFound) {
			t.Fatalf("%s: the branch is there: %v", c.what, err)
		}
		if old, ok := clean[c.rel]; ok {
			writeTestFile(t, root, c.rel, old)
		} else {
			must(t, os.RemoveAll(filepath.Join(root, "b")))
		}
	}

	_, err = moveTo(root, repo, wt, back, plumbing.ZeroHash, plumbing.NewHash(first))
	must(t, err)
	want := map[string]string{"a.md": "a1\n", "b/gone.md": "gone\n", "m.md": "m1\n", ".gitignore": readTestFile(t, root, ".gitignore")}
	if got := readAll(t, root); !maps.Equal(got, want) {
		t.Fatalf("files are %v, want %v", got, want)
	}
	if st, err := Status(root); err != nil || st.Branch != "back" || st.HeadHash != first || len(st.Changes) != 0 {
		t.Fatalf("status: %+v, %v", st, err)
	}
	switchTo(t, root, "main")
	if _, err := os.Stat(filepath.Join(root, "b")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the empty folder stays: %v", err)
	}
	if st, err := Status(root); err != nil || st.Branch != "main" || st.HeadHash != second || len(st.Changes) != 0 {
		t.Fatalf("status: %+v, %v", st, err)
	}
}

// Taking changes back leaves alone what somebody wrote since.
func TestUndoneChangesKeepLaterEdits(t *testing.T) {
	t.Parallel()
	a, b := remotePair(t)
	writeTestFile(t, a, "new.md", "new\n")
	writeTestFile(t, a, "other.md", "other\n")
	to := commitFile(t, a, "doc.md", "changed\n", "Remote")
	push(t, a)
	must(t, Fetch(context.Background(), b, RemoteConfig{Name: "origin"}))
	repo, err := openRepo(b)
	must(t, err)
	wt, err := repo.Worktree()
	must(t, err)
	from, err := commitFiles(repo, plumbing.NewHash(headOf(t, b)))
	must(t, err)
	want, err := commitFiles(repo, plumbing.NewHash(to))
	must(t, err)
	var changes []fileChange
	for _, rel := range []string{"doc.md", "new.md", "other.md"} {
		changes = append(changes, fileChange{rel: rel, from: from[rel], to: want[rel]})
	}
	undo, err := applyChanges(b, repo, wt, changes)
	must(t, err)
	writeTestFile(t, b, "doc.md", "changed, then me\n")
	writeTestFile(t, b, "new.md", "new, then me\n")
	undo()
	got := readAll(t, b)
	if got["doc.md"] != "changed, then me\n" || got["new.md"] != "new, then me\n" {
		t.Fatalf("later edits are gone: %v", got)
	}
	if _, ok := got["other.md"]; ok {
		t.Fatalf("other.md stays: %v", got)
	}
}

// Git ignores the file, so no commit would save what it holds.
func TestPullRefusesToReplaceAnIgnoredFile(t *testing.T) {
	t.Parallel()
	for _, diverged := range []bool{false, true} {
		a, b := remotePair(t)
		commitFile(t, a, "sub/list.txt", "remote\n", "Remote")
		push(t, a)
		if diverged {
			commitFile(t, b, "mine.md", "mine\n", "Local")
		}
		writeTestFile(t, b, "sub/.gitignore", "*.txt\n.gitignore\n")
		writeTestFile(t, b, "sub/list.txt", "mine\n")
		var way *InTheWayError
		if res, err := Pull(context.Background(), b, RemoteConfig{Name: "origin"}); !errors.As(err, &way) || way.Path != "sub/list.txt" {
			t.Fatalf("diverged %v: pull: %+v, %v", diverged, res, err)
		}
		if got := readTestFile(t, b, "sub/list.txt"); got != "mine\n" {
			t.Fatalf("diverged %v: replaced: %q", diverged, got)
		}
		// The same text is not in the way.
		writeTestFile(t, b, "sub/list.txt", "remote\n")
		if res := pull(t, b); res.FastForwarded == diverged || res.AutoMerged != diverged {
			t.Fatalf("diverged %v: pull: %+v", diverged, res)
		}
	}
}

func TestWholeFileChoiceKeepsLaterEdits(t *testing.T) {
	t.Parallel()
	const bin = "\x89PNG\x00"
	for _, remote := range []bool{false, true} {
		a, b := remotePair(t)
		commitFile(t, a, "board.svg", bin+"base", "Board")
		push(t, a)
		pull(t, b)
		commitFile(t, a, "board.svg", bin+"remote", "Remote")
		push(t, a)
		commitFile(t, b, "board.svg", bin+"local", "Local")
		if res := pull(t, b); len(res.Conflicts) != 1 {
			t.Fatalf("pull: %+v", res)
		}
		writeTestFile(t, b, "board.svg", bin+"local, then me")
		var kept []string
		left, err := ResolveBinaryConflict(b, "board.svg", remote, func(rel string) error {
			kept = append(kept, readTestFile(t, b, rel))
			return nil
		})
		must(t, err)
		if len(left) != 0 {
			t.Fatalf("left: %+v", left)
		}
		got := readTestFile(t, b, "board.svg")
		if !remote && (got != bin+"local, then me" || len(kept) != 0) {
			t.Fatalf("keeping the local side: %q, kept %q", got, kept)
		}
		if remote && (got != bin+"remote" || !slices.Equal(kept, []string{bin + "local, then me"})) {
			t.Fatalf("taking the remote side: %q, kept %q", got, kept)
		}
	}
}

// A copy that cannot be made stops the file from being replaced.
func TestWholeFileChoiceNeedsItsCopy(t *testing.T) {
	t.Parallel()
	a, b := remotePair(t)
	must(t, os.Remove(filepath.Join(a, "doc.md")))
	_, err := CommitAll(a, "Delete", "", "Alice", "a@e.com")
	must(t, err)
	push(t, a)
	commitFile(t, b, "doc.md", "one\ntwo\nthree\nfour\nfive\nsix\n", "Six")
	if res := pull(t, b); len(res.Conflicts) != 1 || res.Conflicts[0].RemoteExists {
		t.Fatalf("a document edited here and deleted there: %+v", res)
	}
	writeTestFile(t, b, "doc.md", "me\n")
	full := errors.New("no space left")
	if _, err := ResolveBinaryConflict(b, "doc.md", true, func(string) error { return full }); !errors.Is(err, full) {
		t.Fatalf("resolve: %v", err)
	}
	if got := readTestFile(t, b, "doc.md"); got != "me\n" {
		t.Fatalf("doc.md is %q", got)
	}
	if err := AbortMerge(b, func(string) error { return full }); !errors.Is(err, full) {
		t.Fatalf("abort: %v", err)
	}
	if pm, err := LoadPendingMerge(b); err != nil || pm == nil {
		t.Fatalf("the merge waits no more: %v, %v", pm, err)
	}
}

// One side deleted the document, the other only added to it. Nobody asked for
// a document with the added lines alone.
func TestDeletedAndExtendedDocumentIsAConflict(t *testing.T) {
	t.Parallel()
	for _, here := range []bool{false, true} {
		a, b := remotePair(t)
		gone, edited := a, b
		if here {
			gone, edited = b, a
		}
		must(t, os.Remove(filepath.Join(gone, "doc.md")))
		_, err := CommitAll(gone, "Delete", "", "Alice", "a@e.com")
		must(t, err)
		commitFile(t, edited, "doc.md", "one\ntwo\nthree\nfour\nfive\nsix\n", "Six")
		push(t, a)
		res := pull(t, b)
		if len(res.Conflicts) != 1 || res.Conflicts[0].LocalExists == here || res.Conflicts[0].RemoteExists != here {
			t.Fatalf("deleted here %v: %+v", here, res)
		}
	}
}

func TestDiscardLeavesWhatChangedMeanwhile(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeTestFile(t, root, "a.md", "original\n")
	must(t, Init(root))
	writeTestFile(t, root, "a.md", "seen, and more\n")
	writeTestFile(t, root, "new.md", "seen, and more\n")
	for _, rel := range []string{"a.md", "new.md"} {
		for _, was := range [][]byte{[]byte("seen\n"), nil} {
			if _, err := DiscardFile(root, rel, was); !errors.Is(err, ErrDirtyWorktree) {
				t.Fatalf("%s: %v", rel, err)
			}
		}
		if got := readTestFile(t, root, rel); got != "seen, and more\n" {
			t.Fatalf("%s is %q", rel, got)
		}
	}
	must(t, os.Remove(filepath.Join(root, "a.md")))
	_, err := DiscardFile(root, "a.md", nil)
	must(t, err)
	if got := readTestFile(t, root, "a.md"); got != "original\n" {
		t.Fatalf("a deleted document comes back as %q", got)
	}
}

func TestDiscardIsUndone(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeTestFile(t, root, "a.md", "original\n")
	must(t, Init(root))
	writeTestFile(t, root, "a.md", "mine\r\n")
	for _, later := range []string{"", "written since\n"} {
		undo, err := DiscardFile(root, "a.md", []byte("mine\r\n"))
		must(t, err)
		if got := readTestFile(t, root, "a.md"); got != "original\n" {
			t.Fatalf("discarded: %q", got)
		}
		want := "mine\r\n"
		if later != "" {
			want = later
			writeTestFile(t, root, "a.md", later)
		}
		if err := undo(); errors.Is(err, ErrDirtyWorktree) != (later != "") {
			t.Fatalf("undo: %v", err)
		}
		if got := readTestFile(t, root, "a.md"); got != want {
			t.Fatalf("after the undo: %q, want %q", got, want)
		}
	}
}

func TestUnlist(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeTestFile(t, root, "old.md", "old\n")
	must(t, Init(root))
	for _, rel := range []string{"added.md", "unknown.md"} {
		writeTestFile(t, root, rel, "new\n")
	}
	repo, err := openRepo(root)
	must(t, err)
	wt, err := repo.Worktree()
	must(t, err)
	_, err = wt.Add("added.md")
	must(t, err)
	for rel, want := range map[string]error{"added.md": nil, "unknown.md": nil, "missing.md": nil, "old.md": ErrBranchMoved} {
		if err := Unlist(root, rel); !errors.Is(err, want) {
			t.Fatalf("%s: %v, want %v", rel, err, want)
		}
	}
	if Unlist(root, "../a.md") == nil || Unlist(root, ".git/config") == nil {
		t.Fatal("it takes a path that is none of a document")
	}
	idx, err := repo.Storer.Index()
	must(t, err)
	if len(idx.Entries) != 2 || idx.Entries[0].Name != ".gitignore" || idx.Entries[1].Name != "old.md" {
		t.Fatalf("Git lists %v", idx)
	}
	for _, rel := range []string{"old.md", "added.md", "unknown.md"} {
		if readTestFile(t, root, rel) == "" {
			t.Fatalf("%s is empty", rel)
		}
	}
}

// Of a link Git keeps where it leads, and of a document also who may run it.
func TestDiscardOfALinkAndAMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("this system has neither")
	}
	t.Parallel()
	root := t.TempDir()
	doc, link := filepath.Join(root, "one.md"), filepath.Join(root, "link.md")
	writeTestFile(t, root, "one.md", "one\n")
	writeTestFile(t, root, "two.md", "two\n")
	must(t, os.Symlink("one.md", link))
	must(t, Init(root))
	is := func(why, leads string, mode os.FileMode, changes int) {
		t.Helper()
		to, err := os.Readlink(link)
		must(t, err)
		info, err := os.Stat(doc)
		must(t, err)
		st, err := Status(root)
		must(t, err)
		if to != leads || info.Mode().Perm() != mode || len(st.Changes) != changes {
			t.Fatalf("%s: the link leads to %s, the mode is %v, changes: %+v", why, to, info.Mode(), st.Changes)
		}
	}
	must(t, os.Remove(link))
	must(t, os.Symlink("two.md", link))
	must(t, os.Chmod(doc, 0o755))
	is("changed", "two.md", 0o755, 2)
	var back []func() error
	for _, path := range []string{link, doc} {
		was, err := ReadFile(path)
		must(t, err)
		undo, err := DiscardFile(root, filepath.Base(path), was)
		must(t, err)
		back = append(back, undo)
	}
	is("discarded", "one.md", 0o644, 0)
	for _, undo := range back {
		must(t, undo())
	}
	is("undone", "two.md", 0o755, 2)
	// Git finds out by itself when a disk knows no modes, and notes it.
	writeTestFile(t, root, ".git/config", readTestFile(t, root, ".git/config")+"[core]\n\tfileMode = false\n")
	is("on such a disk", "two.md", 0o755, 1)
	for _, want := range []filemode.FileMode{filemode.Regular, filemode.Symlink} {
		if want == filemode.Symlink { // takes the place of the document
			must(t, os.Remove(doc))
			must(t, os.Symlink("two.md", doc))
		}
		c, err := CommitAll(root, "Link", "", "", "")
		must(t, err)
		repo, err := openRepo(root)
		must(t, err)
		files, err := commitFiles(repo, plumbing.NewHash(c.Hash))
		must(t, err)
		if got := files["one.md"].Mode; got != want {
			t.Fatalf("committed as %v, want %v", got, want)
		}
	}
}

// Commits made elsewhere while a merge waits stay on the branch.
func TestAbortingAMergeKeepsNewerCommits(t *testing.T) {
	t.Parallel()
	a, b := remotePair(t)
	writeTestFile(t, a, "new.md", "new\n")
	commitFile(t, a, "doc.md", "one\nremote\nthree\nfour\nfive\n", "Remote")
	push(t, a)
	commitFile(t, b, "doc.md", "one\nlocal\nthree\nfour\nfive\n", "Local")
	if res := pull(t, b); len(res.Conflicts) != 1 {
		t.Fatalf("pull: %+v", res)
	}
	repo, err := openRepo(b)
	must(t, err)
	wt, err := repo.Worktree()
	must(t, err)
	writeTestFile(t, b, "doc.md", "one\nin a terminal\nthree\nfour\nfive\n")
	_, err = wt.Add("doc.md")
	must(t, err)
	head, err := repo.Head()
	must(t, err)
	sig := &object.Signature{Name: "Bob", Email: "b@e.com", When: time.Now()}
	made, err := writeCommit(repo, "In a terminal", sig, []plumbing.Hash{head.Hash()})
	must(t, err)

	must(t, AbortMerge(b, func(rel string) error { t.Fatalf("a copy of %s", rel); return nil }))
	st, err := Status(b)
	must(t, err)
	if st.HeadHash != made.String() || len(st.Changes) != 0 || st.PendingMerge != nil {
		t.Fatalf("status: %+v, want head %s", st, made)
	}
	if got := readTestFile(t, b, "doc.md"); got != "one\nin a terminal\nthree\nfour\nfive\n" {
		t.Fatalf("doc.md is %q", got)
	}
}

// On many disks both names are the same file.
func TestPullOfANameInOtherCase(t *testing.T) {
	t.Parallel()
	a, b := remotePair(t)
	must(t, os.Rename(filepath.Join(a, "doc.md"), filepath.Join(a, "tmp.md")))
	must(t, os.Rename(filepath.Join(a, "tmp.md"), filepath.Join(a, "Doc.md")))
	_, err := CommitAll(a, "Rename", "", "Alice", "a@e.com")
	must(t, err)
	push(t, a)
	pull(t, b)
	files, err := os.ReadDir(b)
	must(t, err)
	var names []string
	for _, f := range files {
		names = append(names, f.Name())
	}
	if !slices.Contains(names, "Doc.md") || slices.Contains(names, "doc.md") {
		t.Fatalf("files: %v", names)
	}
	if got := readTestFile(t, b, "Doc.md"); got != "one\ntwo\nthree\nfour\nfive\n" {
		t.Fatalf("Doc.md is %q", got)
	}
}

// A side may have renamed a document, or its folder, while the other went on
// with it.
func TestMergeOfNamesInOtherCase(t *testing.T) {
	t.Parallel()
	const five = "one\ntwo\nthree\nfour\nfive\n"
	for _, c := range []struct {
		name         string
		mine, theirs map[string]string // "" is no file
		want         map[string]string // besides notes/a.md and .gitignore
		conflict     string
	}{
		{"renamed there, edited here", map[string]string{"doc.md": five + "six\n"}, map[string]string{"doc.md": "", "Doc.md": five}, map[string]string{"Doc.md": five + "six\n"}, ""},
		{"renamed here, edited there", map[string]string{"doc.md": "", "Doc.md": five}, map[string]string{"doc.md": five + "six\n"}, map[string]string{"Doc.md": five + "six\n"}, ""},
		{"renamed on both sides", map[string]string{"doc.md": "", "Doc.md": five}, map[string]string{"doc.md": "", "DOC.md": five + "six\n"}, map[string]string{"Doc.md": five + "six\n"}, ""},
		{"renamed there, edited on both sides", map[string]string{"doc.md": "mine\n" + five}, map[string]string{"doc.md": "", "Doc.md": "theirs\n" + five}, map[string]string{"Doc.md": "mine\n" + five}, "Doc.md"},
		{"added on both sides", map[string]string{"new.md": "mine\n"}, map[string]string{"New.md": "theirs\n"}, map[string]string{"doc.md": five, "new.md": "mine\n"}, "new.md"},
		{"its folder renamed there, one added here", map[string]string{"notes/b.md": "b\n"}, map[string]string{"notes/a.md": "", "Notes/a.md": "a\n"}, map[string]string{"doc.md": five, "Notes/a.md": "a\n", "Notes/b.md": "b\n"}, ""},
		{"its folder renamed here, deleted there", map[string]string{"notes/a.md": "", "Notes/a.md": "a\n"}, map[string]string{"notes/a.md": ""}, map[string]string{"doc.md": five}, ""},
		{"a picture renamed there, changed here", map[string]string{"pic.png": "\x00mine"}, map[string]string{"pic.png": "", "Pic.png": "\x00base"}, map[string]string{"doc.md": five, "Pic.png": "\x00mine"}, ""},
		{"a picture renamed here, changed there", map[string]string{"pic.png": "", "Pic.png": "\x00base"}, map[string]string{"pic.png": "\x00theirs"}, map[string]string{"doc.md": five, "Pic.png": "\x00theirs"}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			_, b := remotePair(t)
			onRemote(t, b, map[string]*object.TreeEntry{"notes/a.md": text("a\n"), "pic.png": text("\x00base")})
			pull(t, b)
			theirs := map[string]*object.TreeEntry{"more.md": text("more\n")}
			for rel, content := range c.theirs {
				if theirs[rel] = nil; content != "" {
					theirs[rel] = text(content)
				}
			}
			onRemote(t, b, theirs)
			for _, writes := range []bool{false, true} {
				for rel, content := range c.mine {
					if !writes && content == "" {
						must(t, os.RemoveAll(filepath.Join(b, rel)))
						_ = os.Remove(filepath.Dir(filepath.Join(b, rel)))
					} else if writes && content != "" {
						writeTestFile(t, b, rel, content)
					}
				}
			}
			_, err := CommitAll(b, "Mine", "", "", "")
			must(t, err)
			before := readAll(t, b)
			res, err := Pull(t.Context(), b, RemoteConfig{})
			must(t, err)
			want := maps.Clone(c.want)
			want["more.md"], want[".gitignore"] = "more\n", before[".gitignore"]
			if _, ok := c.theirs["notes/a.md"]; !ok {
				want["notes/a.md"] = "a\n"
			}
			if _, ok := c.theirs["pic.png"]; !ok && c.mine["pic.png"] == "" {
				want["pic.png"] = "\x00base"
			}
			if got := readAll(t, b); !maps.Equal(got, want) {
				t.Fatalf("files are %q, want %q", got, want)
			}
			if c.conflict != "" {
				if len(res.Conflicts) != 1 || res.Conflicts[0].Path != c.conflict {
					t.Fatalf("conflicts: %+v", res.Conflicts)
				}
				must(t, AbortMerge(b, func(rel string) error { t.Errorf("a copy of %s", rel); return nil }))
				want = before
			}
			if got := readAll(t, b); !maps.Equal(got, want) {
				t.Fatalf("files are %q, want %q", got, want)
			}
			if got := filesAt(t, b, headOf(t, b)); !maps.Equal(got, want) {
				t.Fatalf("the commit has %q, want %q", got, want)
			}
			if st, err := Status(b); err != nil || len(st.Changes) != 0 {
				t.Fatalf("status: %+v, %v", st.Changes, err)
			}
		})
	}
}

func TestWholeFileChoiceUnderANameInOtherCase(t *testing.T) {
	t.Parallel()
	_, b := remotePair(t)
	onRemote(t, b, map[string]*object.TreeEntry{"pic.png": text("\x00base")})
	pull(t, b)
	onRemote(t, b, map[string]*object.TreeEntry{"pic.png": text("\x00theirs")})
	must(t, os.Remove(filepath.Join(b, "pic.png")))
	commitFile(t, b, "Pic.png", "\x00mine", "Mine")
	if res := pull(t, b); len(res.Conflicts) != 1 || res.Conflicts[0].Path != "Pic.png" || !res.Conflicts[0].RemoteExists {
		t.Fatalf("conflicts: %+v", res.Conflicts)
	}
	_, err := ResolveBinaryConflict(b, "Pic.png", true, func(string) error { return nil })
	must(t, err)
	if got := readAll(t, b); got["Pic.png"] != "\x00theirs" || got["pic.png"] != "" {
		t.Fatalf("files are %q", got)
	}
}

// Of a file that was only given another name there is nothing to keep.
func TestWholeFileChoiceAfterARenameInCase(t *testing.T) {
	t.Parallel()
	for _, edited := range []bool{false, true} {
		_, b := remotePair(t)
		if _, err := os.Stat(filepath.Join(b, "Doc.md")); err != nil {
			t.Skip("this disk has both")
		}
		add := func(who string) map[string]*object.TreeEntry {
			return map[string]*object.TreeEntry{"pic.png": text("\x00" + who), "a.png": text("\x01" + who + "\x00")}
		}
		onRemote(t, b, add("base"))
		pull(t, b)
		onRemote(t, b, add("theirs"))
		writeTestFile(t, b, "a.png", "\x01mine\x00")
		commitFile(t, b, "pic.png", "\x00mine", "Mine")
		if res := pull(t, b); len(res.Conflicts) != 2 {
			t.Fatalf("conflicts: %+v", res.Conflicts)
		}
		must(t, os.Rename(filepath.Join(b, "pic.png"), filepath.Join(b, "Pic.png")))
		want := 0
		if edited {
			writeTestFile(t, b, "Pic.png", "\x00later")
			want = 1
		}
		_, err := ResolveBinaryConflict(b, "a.png", false, nil)
		must(t, err)
		kept := 0
		// The caller may not know yet.
		left, err := ResolveBinaryConflict(b, "pic.png", true, func(string) error { kept++; return nil })
		must(t, err)
		if got := readAll(t, b); kept != want || len(left) != 0 || got["Pic.png"] != "\x00theirs" {
			t.Fatalf("edited %v: kept %d, left %+v, files %q", edited, kept, left, got)
		}
	}
}

// Files Git ignores keep a folder there under its old name.
func TestPullOfAFolderInOtherCase(t *testing.T) {
	t.Parallel()
	for _, fails := range []bool{false, true} {
		_, b := remotePair(t)
		onRemote(t, b, map[string]*object.TreeEntry{"notes/a.md": text("a\n"), "notes/sub/b.md": text("b\n")})
		pull(t, b)
		writeTestFile(t, b, "notes/sub/.DS_Store", "finder")
		theirs := map[string]*object.TreeEntry{
			"notes/a.md": nil, "Notes/a.md": text("a\n"),
			"notes/sub/b.md": nil, "Notes/Sub/b.md": text("b\n"),
		}
		if fails {
			theirs["z.md"] = text("theirs\n")
			writeTestFile(t, b, ".git/info/exclude", "z.md\n")
			writeTestFile(t, b, "z.md", "mine\n")
		}
		onRemote(t, b, theirs)
		before := readAll(t, b)
		_, err := Pull(t.Context(), b, RemoteConfig{})
		got := readAll(t, b)
		if fails {
			if err == nil || !maps.Equal(got, before) {
				t.Fatalf("%v, files are %q, want %q", err, got, before)
			}
			continue
		}
		must(t, err)
		kept := "Notes/Sub/.DS_Store"
		if _, err := os.Lstat(filepath.Join(b, "notes")); runtime.GOOS == "linux" && err == nil {
			kept = "notes/sub/.DS_Store" // this disk has both folders
		}
		if got["Notes/a.md"] != "a\n" || got["Notes/Sub/b.md"] != "b\n" || got[kept] != "finder" {
			t.Fatalf("files are %q", got)
		}
		if st, err := Status(b); err != nil || len(st.Changes) != 0 {
			t.Fatalf("status: %+v, %v", st.Changes, err)
		}
	}
}

func TestPullOfLinksAndScripts(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no links and no modes to change")
	}
	t.Parallel()
	for _, diverged := range []bool{false, true} {
		a, b := remotePair(t)
		commitFile(t, a, "run.sh", "echo\n", "Script")
		push(t, a)
		pull(t, b)
		must(t, os.Chmod(filepath.Join(a, "run.sh"), 0o755))
		must(t, os.Symlink("doc.md", filepath.Join(a, "link.md")))
		commitFile(t, a, "new.sh", "echo\n", "Links")
		push(t, a)
		if diverged {
			commitFile(t, b, "mine.md", "mine\n", "Local")
		}
		pull(t, b)
		if info, err := os.Lstat(filepath.Join(b, "run.sh")); err != nil || info.Mode().Perm()&0o111 == 0 {
			t.Fatalf("diverged %v: run.sh: %v, %v", diverged, info, err)
		}
		if to, err := os.Readlink(filepath.Join(b, "link.md")); err != nil || to != "doc.md" {
			t.Fatalf("diverged %v: link.md: %q, %v", diverged, to, err)
		}
		if st, err := Status(b); err != nil || len(st.Changes) != 0 {
			t.Fatalf("diverged %v: status: %+v, %v", diverged, st.Changes, err)
		}
	}
}

func switchTo(t *testing.T, root, branch string) {
	t.Helper()
	_, err := SwitchBranch(root, branch)
	must(t, err)
}

// whileWorking lets a test act once something of that kind is needed: a commit,
// or what a document holds.
type whileWorking struct {
	storage.Storer
	kind plumbing.ObjectType
	act  func()
}

func (s *whileWorking) EncodedObject(kind plumbing.ObjectType, hash plumbing.Hash) (plumbing.EncodedObject, error) {
	if act := s.act; act != nil && kind == s.kind {
		s.act = nil
		act()
	}
	return s.Storer.EncodedObject(kind, hash)
}

// If ours took the place of what is committed in a terminal at the same time,
// no branch would lead to that any more.
func TestBranchMovedByAnotherProgram(t *testing.T) {
	t.Parallel()
	a, b := remotePair(t)
	first := headOf(t, b)
	second := commitFile(t, b, "doc.md", "one\nlocal\nthree\nfour\nfive\n", "Local")
	elsewhere := func(name, on string) string {
		return inTerminal(t, b, func(idx *index.Index) {
			e := *idx.Entries[0]
			e.Name = name
			idx.Entries = append(idx.Entries, &e)
		}, on)
	}
	repo, wt, err := openTree(b)
	must(t, err)
	var third string
	repo.Storer = &whileWorking{repo.Storer, plumbing.BlobObject, func() { third = elsewhere("3.md", second) }}
	before := readAll(t, b)
	if _, err := moveTo(b, repo, wt, "refs/heads/main", plumbing.NewHash(second), plumbing.NewHash(first)); !errors.Is(err, ErrBranchMoved) {
		t.Fatalf("going back: %v", err)
	}
	if got := readAll(t, b); !maps.Equal(got, before) || headOf(t, b) != third {
		t.Fatalf("files are %v, want %v; the last commit is not %s", got, before, third)
	}
	by := &object.Signature{Name: "Me", When: time.Now()}
	if _, err := writeCommit(repo, "Late", by, []plumbing.Hash{plumbing.NewHash(second)}); !errors.Is(err, ErrBranchMoved) || headOf(t, b) != third {
		t.Fatalf("a commit: %v", err)
	}

	commitFile(t, a, "doc.md", "one\nremote\nthree\nfour\nfive\n", "Remote")
	push(t, a)
	writeTestFile(t, b, "3.md", ".arcmd/\n.DS_Store\n")
	if res := pull(t, b); len(res.Conflicts) != 1 {
		t.Fatalf("pull: %+v", res)
	}
	writeTestFile(t, b, "doc.md", "edited\n")
	var fourth string
	must(t, AbortMerge(b, func(string) error { fourth = elsewhere("4.md", third); return nil }))
	if got := headOf(t, b); got != fourth {
		t.Fatalf("after giving up the merge the last commit is %s, want %s", got, fourth)
	}
}

// A pull looks at the history before it moves the branch, which takes a while
// for a long one.
func TestCommitWhileAPullTakesIn(t *testing.T) {
	t.Parallel()
	a, b := remotePair(t)
	first := headOf(t, b)
	commitFile(t, a, "doc.md", "one\nremote\nthree\nfour\nfive\n", "Remote")
	push(t, a)
	must(t, Fetch(t.Context(), b, RemoteConfig{}))
	repo, wt, err := openTree(b)
	must(t, err)
	var made string
	repo.Storer = &whileWorking{repo.Storer, plumbing.CommitObject, func() {
		writeTestFile(t, b, "mine.md", "mine\n")
		made = inTerminal(t, b, func(idx *index.Index) {
			hash, err := writeBlob(repo, []byte("mine\n"))
			must(t, err)
			idx.Entries = append(idx.Entries, &index.Entry{Name: "mine.md", Mode: filemode.Regular, Hash: hash})
		}, first)
	}}
	if _, err := takeIn(b, repo, wt, RemoteConfig{Name: "origin"}); !errors.Is(err, ErrBranchMoved) || headOf(t, b) != made {
		t.Fatalf("%v; the last commit is %s, want %s", err, headOf(t, b), made)
	}
	if res := pull(t, b); !res.AutoMerged || readTestFile(t, b, "mine.md") != "mine\n" {
		t.Fatalf("the next pull: %+v", res)
	}
}

// Git can leave a part of the files out of the folder. They are not deleted.
func TestFilesLeftOutOfTheFolder(t *testing.T) {
	t.Parallel()
	a, b := remotePair(t)
	first := commitFile(t, b, "out/b.md", "b\n", "First")
	commitFile(t, b, "out/b.md", "b two\n", "Second")
	push(t, b)
	pull(t, a)
	inTerminalIndex(t, b, func(idx *index.Index) {
		e, err := idx.Entry("out/b.md")
		must(t, err)
		e.SkipWorktree, idx.Version = true, 3
	})
	must(t, os.RemoveAll(filepath.Join(b, "out")))
	last := commitFile(t, b, "doc.md", "mine\n", "Mine")
	if got := filesAt(t, b, last); got["out/b.md"] != "b two\n" {
		t.Fatalf("the commit has %q", got)
	}
	commitFile(t, a, "out/b.md", "b three\n", "Theirs")
	push(t, a)
	_, _, rewind := RewindToCommit(b, first)
	_, pulled := Pull(t.Context(), b, RemoteConfig{Name: "origin"})
	for what, err := range map[string]error{"rewind": rewind, "pull": pulled} {
		if !errors.Is(err, ErrSparse) {
			t.Errorf("%s: %v", what, err)
		}
	}
	if snap, err := Status(b); err != nil || snap.HeadHash != last || len(snap.Changes) != 0 || snap.PendingMerge != nil {
		t.Fatalf("%+v, %v", snap, err)
	}
}

// A discard that cannot be written down is taken back.
func TestDiscardWithoutAnIndex(t *testing.T) {
	t.Parallel()
	_, b := remotePair(t)
	writeTestFile(t, b, "doc.md", "mine\n")
	must(t, os.Rename(filepath.Join(b, ".git", "index"), filepath.Join(b, ".git", "index.away")))
	must(t, os.Mkdir(filepath.Join(b, ".git", "index"), 0o755))
	if _, err := DiscardFile(b, "doc.md", []byte("mine\n")); err == nil || readTestFile(t, b, "doc.md") != "mine\n" {
		t.Fatalf("%v; the document is %q", err, readTestFile(t, b, "doc.md"))
	}
}
