package spacegit

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
)

func TestRemoteMoved(t *testing.T) {
	t.Parallel()
	a, b := remotePair(t)
	moved := func() bool {
		t.Helper()
		m, err := RemoteMoved(context.Background(), b, RemoteConfig{Name: "origin"})
		must(t, err)
		return m
	}
	if moved() {
		t.Fatal("nothing was pushed yet")
	}
	commitFile(t, a, "doc.md", "one\nTWO\n", "Change two")
	push(t, a)
	if !moved() {
		t.Fatal("the remote has a new commit")
	}
	must(t, Fetch(context.Background(), b, RemoteConfig{Name: "origin"}))
	if moved() {
		t.Fatal("the new commit was fetched")
	}
	if tl := timeline(t, b, 0); tl.Behind != 1 {
		t.Fatalf("behind by %d, want 1", tl.Behind)
	}
	must(t, CreateBranch(b, "draft"))
	if moved() {
		t.Fatal("the remote does not have this branch")
	}
}

// What a merge itself wrote can be thrown away with it, what was done since
// cannot.
func TestAbortedMergeKeepsWhatWasEdited(t *testing.T) {
	t.Parallel()
	a, b := remotePair(t)
	writeTestFile(t, a, "other.md", "other\n")
	commitFile(t, a, "gone.md", "gone\n", "Add two")
	push(t, a)
	pull(t, b)
	writeTestFile(t, a, "new.md", "new\n")
	writeTestFile(t, a, "other.md", "remote\n")
	commitFile(t, a, "doc.md", "one\nremote\nthree\nfour\nfive\n", "Remote")
	push(t, a)
	commitFile(t, b, "doc.md", "one\nlocal\nthree\nfour\nfive\n", "Local")
	var kept []string
	keep := func(rel string) error {
		kept = append(kept, rel+": "+readTestFile(t, b, rel))
		return nil
	}
	before := readAll(t, b)
	if res := pull(t, b); len(res.Conflicts) != 1 {
		t.Fatalf("conflicts: %+v", res.Conflicts)
	}
	if MergeSince(b).IsZero() {
		t.Fatal("a merge waits")
	}
	must(t, AbortMerge(b, keep))
	if got := readAll(t, b); len(kept) != 0 || !maps.Equal(got, before) {
		t.Fatalf("the merge alone counts as edited: %v, files %v", kept, got)
	}

	pull(t, b)
	writeTestFile(t, b, "other.md", "remote, then me\n")
	writeTestFile(t, b, "gone.md", "me too\n")
	writeTestFile(t, b, "mine.md", "stays when the merge is aborted\n")
	writeTestFile(t, b, "doc.md", "one\nboth\nthree\nfour\nfive\n")
	left, err := MarkConflictResolved(b, "doc.md")
	must(t, err)
	if len(left) != 0 {
		t.Fatalf("left: %+v", left)
	}
	pm, err := LoadPendingMerge(b)
	must(t, err)
	if !slices.Equal(pm.Resolved, []string{"doc.md"}) {
		t.Fatalf("resolved: %v", pm.Resolved)
	}

	must(t, AbortMerge(b, keep))
	slices.Sort(kept)
	if want := []string{"doc.md: one\nboth\nthree\nfour\nfive\n", "gone.md: me too\n", "other.md: remote, then me\n"}; !slices.Equal(kept, want) {
		t.Fatalf("kept: %q, want %q", kept, want)
	}
	before["mine.md"] = "stays when the merge is aborted\n"
	if got := readAll(t, b); !maps.Equal(got, before) {
		t.Fatalf("files are %v, want %v", got, before)
	}
	if !MergeSince(b).IsZero() {
		t.Fatal("no merge waits any more")
	}
}

// A merge that cannot be given up as a whole stays as it is. With a part of
// the documents back, committing it would undo what the remote has in them.
func TestAbortedMergeIsGivenUpAsAWhole(t *testing.T) {
	t.Parallel()
	a, b := remotePair(t)
	others := func(text string) {
		for i := range 20 {
			writeTestFile(t, a, fmt.Sprintf("%02d.md", i), text)
		}
	}
	others("old\n")
	commitFile(t, a, "gone.md", "gone\n", "Add")
	push(t, a)
	pull(t, b)
	others("remote\n")
	must(t, os.Remove(filepath.Join(a, "gone.md")))
	commitFile(t, a, "doc.md", "one\nremote\nthree\nfour\nfive\n", "Remote")
	push(t, a)
	commitFile(t, b, "doc.md", "one\nlocal\nthree\nfour\nfive\n", "Local")
	if res := pull(t, b); len(res.Conflicts) != 1 {
		t.Fatalf("conflicts: %+v", res.Conflicts)
	}
	writeTestFile(t, b, "doc.md", "one\nboth\nthree\nfour\nfive\n")

	stays := func(why string, keep func(rel string) error, wanted func(error) bool) {
		t.Helper()
		before := readAll(t, b)
		if err := AbortMerge(b, keep); !wanted(err) {
			t.Fatalf("%s: %v", why, err)
		}
		if got := readAll(t, b); !maps.Equal(got, before) {
			t.Fatalf("%s: files are %v, want %v", why, got, before)
		}
		if st, err := Status(b); err != nil || st.PendingMerge == nil || len(st.PendingMerge.Conflicts) != 1 {
			t.Fatalf("%s: the merge is %+v, %v", why, st.PendingMerge, err)
		}
	}
	full := errors.New("no space left")
	stays("without a copy", func(string) error { return full }, func(err error) bool { return errors.Is(err, full) })
	writeTestFile(t, b, "gone.md/mine.txt", "in the way\n")
	stays("with a folder in the way", func(string) error { return nil }, func(err error) bool {
		way := new(InTheWayError)
		return errors.As(err, &way) && way.Path == "gone.md"
	})

	must(t, os.RemoveAll(filepath.Join(b, "gone.md")))
	_, err := MarkConflictResolved(b, "doc.md")
	must(t, err)
	_, err = CommitAll(b, "Merge", "", "Bob", "b@e.com")
	must(t, err)
	push(t, b)
	pull(t, a)
	if got := readAll(t, a); got["00.md"] != "remote\n" || got["19.md"] != "remote\n" || got["doc.md"] != "one\nboth\nthree\nfour\nfive\n" {
		t.Fatalf("the merge undoes what the remote had: %v", got)
	}
}

// What the remote renamed gets its name back, also where a folder has taken it
// and where the two names are one file.
func TestAbortedMergeTakesNamesBack(t *testing.T) {
	t.Parallel()
	a, b := remotePair(t)
	writeTestFile(t, a, "license", "text\n")
	commitFile(t, a, "notes.md", "notes\n", "Add")
	push(t, a)
	pull(t, b)
	must(t, os.Remove(filepath.Join(a, "license")))
	writeTestFile(t, a, "license/mit.txt", "text\n")
	must(t, os.Rename(filepath.Join(a, "notes.md"), filepath.Join(a, "Notes.md")))
	commitFile(t, a, "doc.md", "one\nremote\nthree\nfour\nfive\n", "Remote")
	push(t, a)
	commitFile(t, b, "doc.md", "one\nlocal\nthree\nfour\nfive\n", "Local")
	before := readAll(t, b)
	if res := pull(t, b); len(res.Conflicts) != 1 {
		t.Fatalf("conflicts: %+v", res.Conflicts)
	}
	if got := readAll(t, b); got["Notes.md"] != "notes\n" || got["license/mit.txt"] != "text\n" {
		t.Fatalf("setup: %v", got)
	}
	must(t, AbortMerge(b, func(rel string) error { t.Errorf("a copy of %s", rel); return nil }))
	if got := readAll(t, b); !maps.Equal(got, before) {
		t.Fatalf("files are %v, want %v", got, before)
	}
	if st, err := Status(b); err != nil || len(st.Changes) != 0 {
		t.Fatalf("status: %+v, %v", st.Changes, err)
	}
}

// On many disks a document that the user renames only in case, while the merge
// waits, is still the one that the merge brought or changed.
func TestAbortedMergeAfterARenameInCase(t *testing.T) {
	t.Parallel()
	for from, to := range map[string]string{
		"new.md": "New.md", "changed.md": "Changed.md", "other.md": "Other.md", "doc.md": "Doc.md", "notes/a.md": "Notes/a.md",
		"back.md": "Back.md", // which the remote had just taken away from it
	} {
		for _, edited := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, edited %v", to, edited), func(t *testing.T) {
				t.Parallel()
				_, b := remotePair(t)
				if _, err := os.Stat(filepath.Join(b, "Doc.md")); err != nil {
					t.Skip("this disk has both")
				}
				onRemote(t, b, map[string]*object.TreeEntry{
					"changed.md": text("old\n"), "other.md": text("other\n"), "Back.md": text("back\n"), "notes/a.md": text("a\n"), "notes/b.md": text("b\n"),
				})
				pull(t, b)
				onRemote(t, b, map[string]*object.TreeEntry{
					"doc.md": text("one\nremote\nthree\nfour\nfive\n"), "changed.md": text("new\n"), "new.md": text("new\n"), "notes/a.md": text("remote\n"),
					"Back.md": nil, "back.md": text("back\n"),
				})
				commitFile(t, b, "doc.md", "one\nlocal\nthree\nfour\nfive\n", "Local")
				before := readAll(t, b)
				if res := pull(t, b); len(res.Conflicts) != 1 {
					t.Fatalf("conflicts: %+v", res.Conflicts)
				}
				first, _, _ := strings.Cut(from, "/")
				now, _, _ := strings.Cut(to, "/")
				must(t, os.Rename(filepath.Join(b, first), filepath.Join(b, now)))
				var want, kept []string
				if edited {
					writeTestFile(t, b, to, "mine\n")
					want = []string{to + ": mine\n"}
				}
				must(t, AbortMerge(b, func(rel string) error {
					kept = append(kept, rel+": "+readTestFile(t, b, rel))
					return nil
				}))
				if got := readAll(t, b); !maps.Equal(got, before) || !slices.Equal(kept, want) {
					t.Fatalf("files are %q, want %q; kept %q, want %q", got, before, kept, want)
				}
				if st, err := Status(b); err != nil || len(st.Changes) != 0 || st.PendingMerge != nil {
					t.Fatalf("status: %+v, %v", st, err)
				}
			})
		}
	}
}

func TestConflictAfterARenameInCase(t *testing.T) {
	t.Parallel()
	for _, theirs := range []bool{false, true} {
		_, b := remotePair(t)
		if _, err := os.Stat(filepath.Join(b, "Doc.md")); err != nil {
			t.Skip("this disk has both")
		}
		onRemote(t, b, map[string]*object.TreeEntry{"doc.md": text("one\nremote\n")})
		commitFile(t, b, "doc.md", "one\nlocal\n", "Local")
		if res := pull(t, b); len(res.Conflicts) != 1 {
			t.Fatalf("conflicts: %+v", res.Conflicts)
		}
		must(t, os.Rename(filepath.Join(b, "doc.md"), filepath.Join(b, "Doc.md")))
		st, err := Status(b)
		must(t, err)
		if cf := st.PendingMerge.Conflicts[0]; cf.Path != "Doc.md" || cf.RemotePath != "doc.md" {
			t.Fatalf("it is about %q, which the remote calls %q", cf.Path, cf.RemotePath)
		}
		want, left := "one\nremote\n", []MergeConflict(nil)
		if theirs {
			left, err = ResolveBinaryConflict(b, "Doc.md", true, func(string) error { return nil })
		} else {
			want = "one\nlocal and remote\n"
			writeTestFile(t, b, "Doc.md", want)
			left, err = MarkConflictResolved(b, "doc.md") // the caller may not know yet
		}
		if err != nil || len(left) != 0 {
			t.Fatalf("still to decide: %+v, %v", left, err)
		}
		_, err = CommitAll(b, "", "", "", "")
		must(t, err)
		if got := filesAt(t, b, headOf(t, b)); got["Doc.md"] != want || got["doc.md"] != "" {
			t.Fatalf("the commit has %q", got)
		}
	}
}

// A folder that the merge gave another case gets its name back, also when the
// user deleted a document of the merge in it.
func TestAbortedMergeNamesAFolderAgain(t *testing.T) {
	t.Parallel()
	for _, deleted := range []string{"", "Notes/a.md", "Notes/new.md"} {
		t.Run("deleted "+deleted, func(t *testing.T) {
			t.Parallel()
			_, b := remotePair(t)
			onRemote(t, b, map[string]*object.TreeEntry{"notes/a.md": text("a\n"), "notes/b.md": text("b\n")})
			pull(t, b)
			onRemote(t, b, map[string]*object.TreeEntry{
				"doc.md": text("one\nremote\nthree\nfour\nfive\n"), "notes/a.md": nil, "notes/b.md": nil,
				"Notes/a.md": text("remote\n"), "Notes/b.md": text("b\n"), "Notes/new.md": text("new\n"),
			})
			commitFile(t, b, "doc.md", "one\nlocal\nthree\nfour\nfive\n", "Local")
			want := readAll(t, b)
			if res := pull(t, b); len(res.Conflicts) != 1 {
				t.Fatalf("conflicts: %+v", res.Conflicts)
			}
			writeTestFile(t, b, "Notes/mine.md", "mine\n")
			if deleted != "" {
				must(t, os.Remove(filepath.Join(b, filepath.FromSlash(deleted))))
			}
			must(t, AbortMerge(b, func(rel string) error { t.Errorf("a copy of %s", rel); return nil }))
			got := readAll(t, b)
			mine := "Notes/mine.md"
			if _, err := os.Stat(filepath.Join(b, "DOC.md")); err == nil { // the disk ignores case
				mine = "notes/mine.md"
			}
			if want[mine] = "mine\n"; !maps.Equal(got, want) {
				t.Fatalf("files are %q, want %q", got, want)
			}
			if st, err := Status(b); err != nil || len(st.Changes) != 1 || st.Changes[0].Path != mine {
				t.Fatalf("status: %+v, %v", st.Changes, err)
			}
		})
	}
}

// When a merge cannot be given up, nothing changes, nor does the name that the
// user gave a folder since.
func TestFailedAbortLeavesFoldersAlone(t *testing.T) {
	t.Parallel()
	for _, now := range []string{"notes", "NOTES"} {
		t.Run(now, func(t *testing.T) {
			t.Parallel()
			_, b := remotePair(t)
			onRemote(t, b, map[string]*object.TreeEntry{"notes/a.md": text("a\n"), "old.md": text("old\n")})
			pull(t, b)
			onRemote(t, b, map[string]*object.TreeEntry{
				"doc.md": text("one\nremote\nthree\nfour\nfive\n"), "notes/a.md": nil, "Notes/a.md": text("a\n"), "old.md": nil,
			})
			commitFile(t, b, "doc.md", "one\nlocal\nthree\nfour\nfive\n", "Local")
			if res := pull(t, b); len(res.Conflicts) != 1 {
				t.Fatalf("conflicts: %+v", res.Conflicts)
			}
			must(t, os.Rename(filepath.Join(b, "Notes"), filepath.Join(b, now)))
			writeTestFile(t, b, "old.md/mine.md", "mine\n")
			before := readAll(t, b)
			var in *InTheWayError
			if err := AbortMerge(b, nil); !errors.As(err, &in) || in.Path != "old.md" {
				t.Fatalf("given up: %v", err)
			}
			if got := readAll(t, b); !maps.Equal(got, before) {
				t.Fatalf("files are %q, want %q", got, before)
			}
		})
	}
}

// Another program may commit on the branch while a merge is given up.
func TestAbortedMergeLeavesTheBranchAlone(t *testing.T) {
	t.Parallel()
	_, b := remotePair(t)
	onRemote(t, b, map[string]*object.TreeEntry{"doc.md": text("one\nremote\nthree\nfour\nfive\n"), "new.md": text("new\n")})
	commitFile(t, b, "doc.md", "one\nlocal\nthree\nfour\nfive\n", "Local")
	if res := pull(t, b); len(res.Conflicts) != 1 {
		t.Fatalf("conflicts: %+v", res.Conflicts)
	}
	branch, old := filepath.Join(b, ".git", "refs", "heads", "main"), time.Now().Add(-time.Hour).Truncate(time.Second)
	must(t, os.Chtimes(branch, old, old))
	must(t, AbortMerge(b, nil))
	if info, err := os.Stat(branch); err != nil || !info.ModTime().Equal(old) {
		t.Fatalf("the branch is written: %v", err)
	}
	if st, err := Status(b); err != nil || len(st.Changes) != 0 {
		t.Fatalf("status: %+v, %v", st.Changes, err)
	}
}

// With a conflict in one document the merge still has everything else the
// remote did, also what the disk or the panel does not show. Given up, nothing
// of it stays.
func TestMergeWithConflictHasTheRest(t *testing.T) {
	t.Parallel()
	_, b := remotePair(t)
	script := func(text string, mode filemode.FileMode) *object.TreeEntry {
		return &object.TreeEntry{Name: "#!/bin/sh\n" + text, Mode: mode}
	}
	onRemote(t, b, map[string]*object.TreeEntry{
		".arcmd/templates/a.md": text("a\n"), ".arcmd/templates/b.md": text("b\n"), ".arcmd/templates/gone.md": text("gone\n"),
		".gitignore": text("*.log\n"), "tool.sh": script("", filemode.Regular), "both.sh": script("", filemode.Regular), "old.log": text("old\n"),
	})
	pull(t, b)
	must(t, os.Remove(filepath.Join(b, "old.log")))
	writeTestFile(t, b, "both.sh", "#!/bin/sh\nhere\n")
	commitFile(t, b, "doc.md", "one\nlocal\nthree\nfour\nfive\n", "Local")
	// Somebody works with this one, and no commit ever has it.
	writeTestFile(t, b, ".arcmd/templates/b.md", "mine\n")
	before := readAll(t, b)
	there := map[string]*object.TreeEntry{
		".arcmd/templates/a.md": text("A\n"), ".arcmd/templates/b.md": text("B\n"), ".arcmd/templates/gone.md": nil, ".arcmd/templates/new.md": text("new\n"),
		"doc.md": text("one\nremote\nthree\nfour\nfive\n"), "new.log": text("listed all the same\n"), "old.log": text("old, and changed\n"),
		"run.sh": script("", filemode.Executable), "tool.sh": script("", filemode.Executable), "both.sh": script("there\n", filemode.Executable),
		"link": {Name: "doc.md", Mode: filemode.Symlink},
		"lib":  {Mode: filemode.Submodule, Hash: plumbing.NewHash("1111111111111111111111111111111111111111")},
	}
	remote := onRemote(t, b, there)
	keep := func(rel string) error { t.Errorf("a copy of %s", rel); return nil }

	if res := pull(t, b); len(res.Conflicts) != 3 {
		t.Fatalf("pull: %+v", res)
	}
	must(t, AbortMerge(b, keep))
	if got := readAll(t, b); !maps.Equal(got, before) {
		t.Fatalf("given up, files are %v, want %v", got, before)
	}
	if st, err := Status(b); err != nil || len(st.Changes) != 0 {
		t.Fatalf("given up: %+v, %v", st.Changes, err)
	}

	if res := pull(t, b); len(res.Conflicts) != 3 {
		t.Fatalf("pull again: %+v", res)
	}
	for rel, both := range map[string]string{"doc.md": "one\nboth\nthree\nfour\nfive\n", "both.sh": "#!/bin/sh\nthere\n"} {
		writeTestFile(t, b, rel, both)
		_, err := MarkConflictResolved(b, rel)
		must(t, err)
	}
	_, err := ResolveBinaryConflict(b, "old.log", true, keep)
	must(t, err)
	made, err := CommitAll(b, "Merge", "", "Bob", "b@e.com")
	must(t, err)
	repo, err := openRepo(b)
	must(t, err)
	got, err := commitFiles(repo, plumbing.NewHash(made.Hash))
	must(t, err)
	st, err := Status(b)
	must(t, err)
	origin, err := git.PlainOpen(st.RemoteURL)
	must(t, err)
	want, err := commitFiles(origin, remote)
	must(t, err)
	for rel := range there {
		if got[rel] != want[rel] && rel != "doc.md" {
			t.Errorf("%s: the merge has %v, the remote %v", rel, got[rel], want[rel])
		}
	}
	if len(st.Changes) != 0 || readTestFile(t, b, ".arcmd/templates/b.md") != "mine\n" {
		t.Errorf("afterwards: %+v, b.md is %q", st.Changes, readTestFile(t, b, ".arcmd/templates/b.md"))
	}
}
