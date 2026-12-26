package spacegit

import (
	"errors"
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
	format "github.com/go-git/go-git/v5/plumbing/format/config"
	"github.com/go-git/go-git/v5/plumbing/format/index"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// filesAt returns what the documents of a commit hold.
func filesAt(t *testing.T, root, hash string) map[string]string {
	t.Helper()
	repo, err := openRepo(root)
	must(t, err)
	files, err := commitFiles(repo, plumbing.NewHash(hash))
	must(t, err)
	texts := map[string]string{}
	for rel, e := range files {
		if e.Mode == filemode.Submodule {
			texts[rel] = e.Hash.String()
			continue
		}
		data, err := readBlob(repo, e.Hash)
		must(t, err)
		texts[rel] = string(data)
	}
	return texts
}

// inTerminal commits what the index has, as another Git program would.
func inTerminal(t *testing.T, root string, edit func(idx *index.Index), parents ...string) string {
	t.Helper()
	repo := inTerminalIndex(t, root, edit)
	var before []plumbing.Hash
	for _, p := range parents {
		before = append(before, plumbing.NewHash(p))
	}
	made, err := writeCommit(repo, "In a terminal", &object.Signature{Name: "Bob", When: time.Now()}, before)
	must(t, err)
	return made.String()
}

// inTerminalIndex edits the index alone.
func inTerminalIndex(t *testing.T, root string, edit func(idx *index.Index)) *git.Repository {
	t.Helper()
	repo, err := openRepo(root)
	must(t, err)
	idx, err := repo.Storer.Index()
	must(t, err)
	edit(idx)
	must(t, repo.Storer.SetIndex(idx))
	return repo
}

// A file that another program took out of the index alone is as it was in the
// last commit, or changed since. A commit puts it there again.
func TestFileOutOfTheIndex(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	must(t, Init(root))
	commitFile(t, root, "a.md", "one\n", "First")
	commitFile(t, root, "b.bin", "\x00\x01", "Second")
	inTerminalIndex(t, root, func(idx *index.Index) { idx.Entries = nil })
	changes := func() []FileChange {
		snap, err := Status(root)
		must(t, err)
		return snap.Changes
	}
	if got := changes(); len(got) != 0 {
		t.Fatalf("nothing changed, got %+v", got)
	}
	must(t, CreateBranch(root, "idea"))
	switchTo(t, root, "main") // there is nothing to commit first
	writeTestFile(t, root, "a.md", "one\ntwo\n")
	if got := changes(); len(got) != 1 || got[0] != (FileChange{Path: "a.md", Status: StatusModified, Added: 1}) {
		t.Fatalf("got %+v", got)
	}
	_, err := CommitAll(root, "Third", "", "", "")
	must(t, err)
	if got := changes(); len(got) != 0 {
		t.Fatalf("all is committed, got %+v", got)
	}

	// With the file ignored the next commit is without it.
	inTerminalIndex(t, root, func(idx *index.Index) {
		_, err := idx.Remove("a.md")
		must(t, err)
	})
	writeTestFile(t, root, ".gitignore", "a.md\n")
	if got := changes(); len(got) != 2 || got[1].Path != "a.md" || got[1].Status != StatusDeleted {
		t.Fatalf("got %+v", got)
	}
}

// A merge is committed from the index, and has all documents nevertheless.
func TestMergeAfterAnotherProgramChangedTheIndex(t *testing.T) {
	t.Parallel()
	a, b := remotePair(t)
	commitFile(t, a, "more.md", "more\n", "More")
	push(t, a)
	commitFile(t, b, "mine.md", "mine\n", "Mine")
	want := readAll(t, b)
	want["more.md"] = "more\n"
	inTerminalIndex(t, b, func(idx *index.Index) {
		idx.Entries = slices.DeleteFunc(idx.Entries, func(e *index.Entry) bool { return e.Name == "doc.md" })
		e := *idx.Entries[0]
		e.Name = "never-was.md" // added and deleted since
		idx.Entries = append(idx.Entries, &e)
	})
	if st, err := Status(b); err != nil || len(st.Changes) != 0 {
		t.Fatalf("status: %+v, %v", st.Changes, err)
	}
	if res := pull(t, b); !res.AutoMerged {
		t.Fatalf("pull: %+v", res)
	}
	if got := filesAt(t, b, headOf(t, b)); !maps.Equal(got, want) {
		t.Fatalf("committed %q, want %q", got, want)
	}
	if st, err := Status(b); err != nil || len(st.Changes) != 0 {
		t.Fatalf("status: %+v, %v", st.Changes, err)
	}
}

// Where files do not show who may run them, all of them may look alike.
func TestCommitWithoutModes(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	must(t, Init(root))
	must(t, editConfig(root, func(cfg *format.Config) { cfg.Section("core").SetOption("filemode", "false") }))
	writeTestFile(t, root, "a.md", "a\n")
	must(t, os.Chmod(filepath.Join(root, "a.md"), 0o755))
	c, err := CommitAll(root, "A", "", "", "")
	must(t, err)
	repo, err := openRepo(root)
	must(t, err)
	files, err := commitFiles(repo, plumbing.NewHash(c.Hash))
	must(t, err)
	if got := files["a.md"].Mode; got != filemode.Regular {
		t.Fatalf("the document is a script: %v", got)
	}
}

// To Git the old name is gone. On many disks it leads to the renamed file.
func TestCommitOfANameInOtherCase(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeTestFile(t, root, "note.md", "mine\n")
	must(t, Init(root))
	for i, name := range []string{"Note.md", "NOTE.md", "note.md"} {
		must(t, os.Rename(filepath.Join(root, []string{"note.md", "Note.md", "NOTE.md"}[i]), filepath.Join(root, "tmp.md")))
		must(t, os.Rename(filepath.Join(root, "tmp.md"), filepath.Join(root, name)))
		c, err := CommitAll(root, "Rename", "", "", "")
		must(t, err)
		if got := filesAt(t, root, c.Hash); len(got) != 2 || got[name] != "mine\n" {
			t.Fatalf("%s: committed %v", name, got)
		}
		if got := readTestFile(t, root, name); got != "mine\n" {
			t.Fatalf("%s: %q", name, got)
		}
	}
}

func TestMergeGoesOnAfterACommitMadeElsewhere(t *testing.T) {
	t.Parallel()
	a, b := remotePair(t)
	theirs := commitFile(t, a, "doc.md", "one\nremote\nthree\nfour\nfive\n", "Remote")
	push(t, a)
	mine := commitFile(t, b, "doc.md", "one\nlocal\nthree\nfour\nfive\n", "Local")
	if res := pull(t, b); len(res.Conflicts) != 1 {
		t.Fatalf("pull: %+v", res)
	}
	elsewhere := inTerminal(t, b, func(idx *index.Index) {
		repo, err := openRepo(b)
		must(t, err)
		hash, err := writeBlob(repo, []byte("more\n"))
		must(t, err)
		idx.Entries = append(idx.Entries, &index.Entry{Name: "more.md", Mode: filemode.Regular, Hash: hash})
	}, mine)
	writeTestFile(t, b, "more.md", "more\n")
	writeTestFile(t, b, "doc.md", "one\nboth\nthree\nfour\nfive\n")
	left, err := MarkConflictResolved(b, "doc.md")
	must(t, err)
	if len(left) != 0 {
		t.Fatalf("left: %+v", left)
	}
	c, err := CommitAll(b, "", "", "", "")
	must(t, err)
	if !slices.Equal(c.Parents, []string{elsewhere, theirs}) {
		t.Fatalf("parents %v, want %s and %s", c.Parents, elsewhere, theirs)
	}
	if got := filesAt(t, b, c.Hash); got["doc.md"] != "one\nboth\nthree\nfour\nfive\n" || got["more.md"] != "more\n" {
		t.Fatalf("committed %v", got)
	}
}

// git reset and git stash take back what a merge wrote while it waits for the
// user, and do not tell. The merge is over then, or its commit would undo what
// the other side changed.
func TestMergeThatAnotherProgramTookBack(t *testing.T) {
	t.Parallel()
	waiting := func() string {
		t.Helper()
		a, b := remotePair(t)
		writeTestFile(t, a, "logo.png", "\x00a")
		commitFile(t, a, "plan.md", "plan\n", "Plan")
		push(t, a)
		pull(t, b)
		writeTestFile(t, a, "logo.png", "\x00theirs")
		writeTestFile(t, a, "plan.md", "plan\nfrom a\n")
		writeTestFile(t, a, "new.md", "from a\n")
		commitFile(t, a, "doc.md", "one\nTWO\n", "Two by a")
		push(t, a)
		writeTestFile(t, b, "logo.png", "\x00mine")
		commitFile(t, b, "doc.md", "one\nzwei\n", "Two by b")
		if res := pull(t, b); len(res.Conflicts) != 2 {
			t.Fatalf("pull: %+v", res)
		}
		_, err := ResolveBinaryConflict(b, "logo.png", false, nil)
		must(t, err)
		return b
	}
	pending := func(root string) *PendingMerge {
		t.Helper()
		st, err := Status(root)
		must(t, err)
		return st.PendingMerge
	}

	b := waiting()
	repo, err := openRepo(b)
	must(t, err)
	wt, err := repo.Worktree()
	must(t, err)
	must(t, wt.Reset(&git.ResetOptions{Mode: git.HardReset}))
	if pm := pending(b); pm != nil {
		t.Errorf("the merge still waits: %+v", pm)
	}
	if res := pull(t, b); len(res.Conflicts) != 2 || readTestFile(t, b, "new.md") != "from a\n" {
		t.Errorf("the next pull: %+v", res)
	}

	// Some of it is still there.
	b = waiting()
	_, err = DiscardFile(b, "plan.md", []byte("plan\nfrom a\n"))
	must(t, err)
	if pending(b) == nil {
		t.Error("the merge is given up for one file")
	}
}

// A camera without a clock and some archives leave files that are older than
// the first time the index can hold.
func TestFilesFromBefore1970(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	old := time.Date(1969, 12, 31, 12, 0, 0, 0, time.UTC)
	write := func(rel, text string) {
		t.Helper()
		writeTestFile(t, root, rel, text)
		must(t, os.Chtimes(filepath.Join(root, rel), old, old))
	}
	write("a.md", "a\n")
	must(t, Init(root))
	write("b.md", "b\n")
	for _, text := range []string{"one\n", "two\n"} {
		write("a.md", text)
		c, err := CommitAll(root, "Change", "", "", "")
		must(t, err)
		if got := filesAt(t, root, c.Hash); got["a.md"] != text || got["b.md"] != "b\n" {
			t.Fatalf("committed %q", got)
		}
		if st, err := Status(root); err != nil || len(st.Changes) != 0 {
			t.Fatalf("status: %+v, %v", st.Changes, err)
		}
	}
}

// Once the branch has what was pulled, there is nothing left to merge.
func TestMergeFinishedElsewhere(t *testing.T) {
	t.Parallel()
	a, b := remotePair(t)
	theirs := commitFile(t, a, "doc.md", "one\nremote\nthree\nfour\nfive\n", "Remote")
	push(t, a)
	mine := commitFile(t, b, "doc.md", "one\nlocal\nthree\nfour\nfive\n", "Local")
	if res := pull(t, b); len(res.Conflicts) != 1 {
		t.Fatalf("pull: %+v", res)
	}
	const both = "one\nboth\nthree\nfour\nfive\n"
	merged := inTerminal(t, b, func(idx *index.Index) {
		repo, err := openRepo(b)
		must(t, err)
		e, err := idx.Entry("doc.md")
		must(t, err)
		e.Hash, err = writeBlob(repo, []byte(both))
		must(t, err)
	}, mine, theirs)
	writeTestFile(t, b, "doc.md", both)
	if snap, err := Status(b); err != nil || snap.PendingMerge != nil || len(snap.Changes) != 0 {
		t.Fatalf("status: %+v, %v", snap, err)
	}
	if _, err := CommitAll(b, "", "", "", ""); !errors.Is(err, ErrNothingToCommit) {
		t.Fatalf("commit: %v", err)
	}
	writeTestFile(t, b, "doc.md", "more\n")
	c, err := CommitAll(b, "More", "", "", "")
	must(t, err)
	if !slices.Equal(c.Parents, []string{merged}) {
		t.Fatalf("parents %v, want %s", c.Parents, merged)
	}
	// It does not come back with the version it began with.
	repo, err := openRepo(b)
	must(t, err)
	must(t, repo.Storer.SetReference(plumbing.NewHashReference("refs/heads/main", plumbing.NewHash(mine))))
	if pm, err := LoadPendingMerge(b); err != nil || pm != nil {
		t.Fatalf("waiting: %+v, %v", pm, err)
	}
}

func TestMergeEndsWhenItsVersionIsLeft(t *testing.T) {
	t.Parallel()
	a, b := remotePair(t)
	first := headOf(t, b)
	commitFile(t, a, "doc.md", "one\nremote\nthree\nfour\nfive\n", "Remote")
	push(t, a)
	commitFile(t, b, "doc.md", "one\nlocal\nthree\nfour\nfive\n", "Local")
	if res := pull(t, b); len(res.Conflicts) != 1 {
		t.Fatalf("pull: %+v", res)
	}
	repo, err := openRepo(b)
	must(t, err)
	must(t, repo.Storer.SetReference(plumbing.NewHashReference("refs/heads/main", plumbing.NewHash(first))))
	_, err = MarkConflictResolved(b, "doc.md")
	must(t, err)
	if _, err := CommitAll(b, "", "", "", ""); !errors.Is(err, ErrMergeHeadMoved) {
		t.Fatalf("commit: %v", err)
	}
}

// A merge that kept all of this side has the files as they were before, and
// still has to be committed before anything else.
func TestSettledMergeWaitsForItsCommit(t *testing.T) {
	t.Parallel()
	a, b := remotePair(t)
	first := headOf(t, b)
	theirs := commitFile(t, a, "doc.md", "one\nremote\nthree\nfour\nfive\n", "Remote")
	push(t, a)
	must(t, CreateBranch(b, "side"))
	must(t, CreateBranch(b, "work"))
	switchTo(t, b, "main")
	mine := commitFile(t, b, "doc.md", "one\nlocal\nthree\nfour\nfive\n", "Local")
	if res := pull(t, b); len(res.Conflicts) != 1 {
		t.Fatalf("pull: %+v", res)
	}
	stays := func(when string, as error) {
		t.Helper()
		_, change := SwitchBranch(b, "side")
		_, _, rewind := RewindToCommit(b, first)
		_, again := Pull(t.Context(), b, RemoteConfig{Name: "origin"})
		for what, err := range map[string]error{"switch": change, "rewind": rewind, "pull": again, "create": CreateBranch(b, "new")} {
			if err == nil || as != nil && !errors.Is(err, as) {
				t.Errorf("%s, %s: %v", when, what, err)
			}
		}
		repo, err := openRepo(b)
		must(t, err)
		if head, err := repo.Head(); err != nil || head.Name().Short() != "main" || head.Hash().String() != mine {
			t.Errorf("%s: now at %v, %v", when, head, err)
		}
	}
	stays("with a conflict", ErrDirtyWorktree)
	writeTestFile(t, b, "doc.md", "one\nlocal\nthree\nfour\nfive\n")
	left, err := MarkConflictResolved(b, "doc.md")
	must(t, err)
	if len(left) != 0 {
		t.Fatalf("left: %+v", left)
	}
	stays("with none left", ErrDirtyWorktree)

	// While the state of the merge cannot be read, there is one.
	state := readTestFile(t, b, ".git/arcmd-merge.json")
	writeTestFile(t, b, ".git/arcmd-merge.json", state[:len(state)/2])
	stays("not to be read", nil)
	if snap, err := Status(b); err == nil {
		t.Errorf("read as %+v", snap)
	}
	writeTestFile(t, b, ".git/arcmd-merge.json", state)
	c, err := CommitAll(b, "", "", "", "")
	must(t, err)
	if !slices.Equal(c.Parents, []string{mine, theirs}) {
		t.Fatalf("parents %v, want %s and %s", c.Parents, mine, theirs)
	}
	switchTo(t, b, "side")
}

// A merge or rebase begun in a terminal ends there. A commit made here would
// forget what it joins.
func TestUnfinishedWorkOfOtherPrograms(t *testing.T) {
	t.Parallel()
	a, _ := remotePair(t)
	must(t, CreateBranch(a, "idea"))
	first := headOf(t, a)
	writeTestFile(t, a, "doc.md", "both\n")
	for _, name := range []string{"MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD", "rebase-merge/onto", "rebase-apply/onto"} {
		writeTestFile(t, a, ".git/"+name, first+"\n")
		_, commit := CommitAll(a, "Mine", "", "", "")
		_, change := SwitchBranch(a, "main")
		_, _, rewind := RewindToCommit(a, first)
		_, pull := Pull(t.Context(), a, RemoteConfig{})
		for _, err := range []error{commit, change, rewind, pull, CreateBranch(a, "new")} {
			if !errors.Is(err, ErrUnfinished) {
				t.Errorf("%s: %v", name, err)
			}
		}
		if st, err := Status(a); err != nil || len(st.Changes) != 1 {
			t.Errorf("%s: status: %+v, %v", name, st.Changes, err)
		}
		must(t, os.RemoveAll(filepath.Join(a, ".git", strings.Split(name, "/")[0])))
	}
	if _, err := CommitAll(a, "Mine", "", "", ""); err != nil {
		t.Fatal(err)
	}
}

// Git ignores more than .gitignore says, and what it ignores may be secret.
func TestIgnoreListsOutsideTheSpace(t *testing.T) {
	home := gitHome(t)
	root := t.TempDir()
	writeTestFile(t, root, "a.md", "a\n")
	must(t, Init(root))
	for _, rel := range []string{"b.md", "sub/server.key", "local.txt", "#x.md"} {
		writeTestFile(t, root, rel, "b\n")
	}
	changed := func() string {
		t.Helper()
		st, err := Status(root)
		must(t, err)
		var names []string
		for _, ch := range st.Changes {
			names = append(names, ch.Path)
		}
		return strings.Join(names, " ")
	}
	if got := changed(); got != "#x.md b.md local.txt sub/server.key" {
		t.Fatalf("changed: %s", got)
	}
	writeTestFile(t, root, ".git/info/exclude", "# comment\r\n\r\nlocal.txt\r\n")
	writeTestFile(t, home, ".config/git/ignore", "*.key\n#x.md\n")
	if got := changed(); got != "#x.md b.md" {
		t.Fatalf("changed: %s", got)
	}
	writeTestFile(t, home, ".gitconfig", "[core]\n\texcludesFile = ~/lists/ignore\n")
	writeTestFile(t, home, "lists/ignore", "b.md\n*.key\n")
	if got := changed(); got != "#x.md" {
		t.Fatalf("changed: %s", got)
	}
	// The repository may have another list than the user's others.
	writeTestFile(t, root, ".git/lists/ignore", "local.txt\n*.md\n")
	must(t, editConfig(root, func(cfg *format.Config) { cfg.Section("core").SetOption("excludesFile", ".git/lists/ignore") }))
	if got := changed(); got != "sub/server.key" {
		t.Fatalf("changed: %s", got)
	}
	must(t, editConfig(root, func(cfg *format.Config) { cfg.Section("core").RemoveOption("excludesFile") }))
	// The space itself has the last word.
	writeTestFile(t, root, ".gitignore", ".arcmd/\n!b.md\n")
	if got := changed(); got != "#x.md .gitignore b.md" {
		t.Fatalf("changed: %s", got)
	}
	writeTestFile(t, root, ".gitignore", strings.Join(defaultGitignoreEntries, "\n")+"\n")
	c, err := CommitAll(root, "More", "", "", "")
	must(t, err)
	if got := filesAt(t, root, c.Hash); len(got) != 3 || got["#x.md"] != "b\n" {
		t.Fatalf("committed %v", got)
	}
}

func TestInitThatFailsCanBeTriedAgain(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeTestFile(t, root, "a.md", "a\n")
	writeTestFile(t, root, ".gitignore/in the way", "")
	if err := Init(root); err == nil || IsRepo(root) {
		t.Fatalf("init: %v, a repository: %v", err, IsRepo(root))
	}
	must(t, os.RemoveAll(filepath.Join(root, ".gitignore")))
	must(t, Init(root))
	if got := filesAt(t, root, headOf(t, root)); got["a.md"] != "a\n" {
		t.Fatalf("committed %v", got)
	}
}

// Git on Windows writes documents with the line endings of Windows and keeps
// them without. Nobody changed those lines.
func TestLineEndingsOfWindows(t *testing.T) {
	t.Parallel()
	a, b := remotePair(t)
	writeTestFile(t, b, "doc.md", "one\r\ntwo\r\nthree\r\nfour\r\nfive\r\n")
	for _, listed := range []bool{true, false} { // or taken out of the index alone
		if !listed {
			inTerminalIndex(t, b, func(idx *index.Index) { idx.Entries = nil })
		}
		if st, err := Status(b); err != nil || len(st.Changes) != 0 {
			t.Fatalf("listed %v: status: %+v, %v", listed, st.Changes, err)
		}
	}
	c := commitFile(t, b, "doc.md", "one\r\ntwo\r\nthree\r\nfour\r\nFIVE\r\n", "Five")
	if got := filesAt(t, b, c)["doc.md"]; got != "one\ntwo\nthree\nfour\nFIVE\n" {
		t.Fatalf("committed %q", got)
	}
	push(t, b)
	pull(t, a)
	commitFile(t, a, "doc.md", "ONE\ntwo\nthree\nfour\nFIVE\n", "One")
	push(t, a)
	if res := pull(t, b); !res.FastForwarded {
		t.Fatalf("pull: %+v", res)
	}
	if got := readTestFile(t, b, "doc.md"); got != "ONE\r\ntwo\r\nthree\r\nfour\r\nFIVE\r\n" {
		t.Fatalf("after a pull: %q", got)
	}
	// A new document keeps what it has, also when both sides are merged.
	writeTestFile(t, b, "win.md", "1\r\n2\r\n3\r\n4\r\n")
	c = commitFile(t, b, "mixed.md", "1\r\n2\n", "New")
	if got := filesAt(t, b, c); got["win.md"] != "1\r\n2\r\n3\r\n4\r\n" || got["mixed.md"] != "1\r\n2\n" {
		t.Fatalf("committed %q", got)
	}
	push(t, b)
	pull(t, a)
	commitFile(t, a, "win.md", "1\r\n2\r\n3\r\nfour\r\n", "Four")
	push(t, a)
	commitFile(t, b, "win.md", "one\r\n2\r\n3\r\n4\r\n", "One")
	if res := pull(t, b); !res.AutoMerged {
		t.Fatalf("pull: %+v", res)
	}
	if got := readTestFile(t, b, "win.md"); got != "one\r\n2\r\n3\r\nfour\r\n" {
		t.Fatalf("merged: %q", got)
	}
	// A renamed document is the same one.
	must(t, os.Remove(filepath.Join(b, "doc.md")))
	c = commitFile(t, b, "renamed.md", "ONE\r\ntwo\r\nthree\r\nfour\r\nFIVE\r\n", "Rename")
	if got := filesAt(t, b, c)["renamed.md"]; got != "ONE\ntwo\nthree\nfour\nFIVE\n" {
		t.Fatalf("committed %q", got)
	}
	// Older texts are not in UTF-8: 会议\n记录\n in GBK.
	commitFile(t, b, "gbk.txt", "\xbb\xe1\xd2\xe9\n\xbc\xc7\xc2\xbc\n", "In GBK")
	c = commitFile(t, b, "gbk.txt", "\xbb\xe1\xd2\xe9\r\n\xbc\xc7\xc2\xbc\r\n2026\r\n", "One more line")
	if got := filesAt(t, b, c)["gbk.txt"]; got != "\xbb\xe1\xd2\xe9\n\xbc\xc7\xc2\xbc\n2026\n" {
		t.Fatalf("committed %q", got)
	}
}

// While ArcMD writes a document, the new text is in a file next to it.
func TestFileBeingWrittenIsNotCommitted(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	must(t, Init(root))
	writeTestFile(t, root, "doc.md", "old\n")
	writeTestFile(t, root, ".doc.md.2718281828.tmp", "ne")
	st, err := Status(root)
	must(t, err)
	if len(st.Changes) != 1 || st.Changes[0].Path != "doc.md" {
		t.Fatalf("changes: %+v", st.Changes)
	}
	c, err := CommitAll(root, "Doc", "", "", "")
	must(t, err)
	if got := filesAt(t, root, c.Hash); len(got) != 2 || got["doc.md"] != "old\n" {
		t.Fatalf("committed %q", got)
	}
}

// A document may get the name a folder had, and the other way around.
func TestCommitOfAFileForAFolder(t *testing.T) {
	t.Parallel()
	for _, note := range []string{"plain\n", "of\r\nWindows\r\n"} {
		root, _ := remotePair(t)
		var made []string
		for _, rel := range []string{"notes/a.md", "notes", "notes/a.md"} {
			must(t, os.RemoveAll(filepath.Join(root, "notes")))
			made = append(made, commitFile(t, root, rel, note, "Notes"))
			got := filesAt(t, root, made[len(made)-1])
			if len(got) != 3 || got[rel] != note {
				t.Fatalf("%s is committed as %q", rel, got)
			}
			push(t, root)
		}
		for i, c := range made {
			_, _, err := RewindToCommit(root, c)
			must(t, err)
			if st, err := Status(root); err != nil || len(st.Changes) != 0 {
				t.Fatalf("version %d: %+v, %v", i, st.Changes, err)
			}
		}
	}
}

// Another repository inside the space is a commit in ours. Which one is for
// other Git programs to say.
func TestSubmoduleStaysAsItIs(t *testing.T) {
	t.Parallel()
	a, b := remotePair(t)
	inner := onRemote(t, a, map[string]*object.TreeEntry{"unrelated.md": text("a commit of its own\n")})
	onRemote(t, a, map[string]*object.TreeEntry{"unrelated.md": nil, "lib": {Mode: filemode.Submodule, Hash: inner}})
	pull(t, a)
	if info, err := os.Stat(filepath.Join(a, "lib")); err != nil || !info.IsDir() {
		t.Fatalf("lib: %v, %v", info, err)
	}
	writeTestFile(t, a, "lib/x.md", "x\n")
	if st, err := Status(a); err != nil || len(st.Changes) != 0 {
		t.Fatalf("status: %+v, %v", st.Changes, err)
	}
	c := commitFile(t, a, "doc.md", "six\n", "Six")
	if got := filesAt(t, a, c); got["lib"] != inner.String() || got["lib/x.md"] != "" {
		t.Fatalf("committed %v", got)
	}
	push(t, a)
	c = commitFile(t, b, "mine.md", "mine\n", "Mine")
	if res := pull(t, b); !res.AutoMerged || filesAt(t, b, res.CommitHash)["lib"] != inner.String() {
		t.Fatalf("pull: %+v", res)
	}
	if _, kept, err := RewindToCommit(b, c); err != nil || kept != "" {
		t.Fatalf("back: %q, %v", kept, err)
	}
	if _, err := os.Stat(filepath.Join(b, "lib")); err == nil {
		t.Fatal("the empty folder stays")
	}
}

// A document that has the name of such a folder is one like any other.
func TestFileForASubmodule(t *testing.T) {
	t.Parallel()
	root, _ := remotePair(t)
	before := headOf(t, root)
	inner := onRemote(t, root, map[string]*object.TreeEntry{"unrelated.md": text("a commit of its own\n")})
	onRemote(t, root, map[string]*object.TreeEntry{"unrelated.md": nil, "lib": {Mode: filemode.Submodule, Hash: inner}})
	pull(t, root)
	with := headOf(t, root)
	must(t, os.Remove(filepath.Join(root, "lib")))
	writeTestFile(t, root, "lib", "mine\n")
	_, _, err := RewindToCommit(root, before)
	must(t, err)
	if got := readTestFile(t, root, "lib"); got != "mine\n" {
		t.Fatalf("after a switch: %q", got)
	}
	must(t, os.Remove(filepath.Join(root, "lib")))
	_, _, err = RewindToCommit(root, with)
	must(t, err)
	must(t, os.Remove(filepath.Join(root, "lib")))
	inTerminalIndex(t, root, func(idx *index.Index) { // git rm --cached lib
		idx.Entries = slices.DeleteFunc(idx.Entries, func(e *index.Entry) bool { return e.Name == "lib" })
	})
	c := commitFile(t, root, "lib", "mine\n", "A document")
	if got := filesAt(t, root, c)["lib"]; got != "mine\n" {
		t.Fatalf("committed %q", got)
	}
}
