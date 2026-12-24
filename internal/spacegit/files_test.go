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
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/transport"
	"github.com/go-git/go-git/v5/plumbing/transport/client"
	"github.com/go-git/go-git/v5/plumbing/transport/file"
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
		if _, err := moveTo(root, repo, wt, back, plumbing.NewHash(first)); !errors.Is(err, c.want) {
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

	_, err = moveTo(root, repo, wt, back, plumbing.NewHash(first))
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
			if err := DiscardFile(root, rel, was); !errors.Is(err, ErrDirtyWorktree) {
				t.Fatalf("%s: %v", rel, err)
			}
		}
		if got := readTestFile(t, root, rel); got != "seen, and more\n" {
			t.Fatalf("%s is %q", rel, got)
		}
	}
	must(t, os.Remove(filepath.Join(root, "a.md")))
	must(t, DiscardFile(root, "a.md", nil))
	if got := readTestFile(t, root, "a.md"); got != "original\n" {
		t.Fatalf("a deleted document comes back as %q", got)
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

// A script stays one that can be run, and a link stays a link.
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
