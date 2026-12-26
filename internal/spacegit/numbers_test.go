package spacegit

import (
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// numberedPair is a space on two computers with a database that numbers its
// records, which has T-1 already.
func numberedPair(t *testing.T) (a, b string) {
	t.Helper()
	a, b = remotePair(t)
	store := database.NewStore(a, taskFile, database.NewDefault("Tasks", database.SourceConfig{Type: database.SourceFolder}))
	must(t, store.AddProperty(database.Property{ID: "no", Key: "no", Name: "No", Type: database.PropUniqueID, UniqueID: &database.UniqueIDConfig{Prefix: "T", Next: 1}}))
	_, err := store.CreateRecord("One", nil, "")
	must(t, err)
	text, err := store.EncodeMarkdown(time.Now())
	must(t, err)
	commitFile(t, a, taskFile, text, "Add tasks")
	push(t, a)
	pull(t, b)
	return a, b
}

// commitLater has the last commit of root be made after minutes.
func commitLater(t *testing.T, root string, minutes int) {
	t.Helper()
	repo, err := git.PlainOpen(root)
	must(t, err)
	wt, err := repo.Worktree()
	must(t, err)
	_, err = wt.Commit("Later", &git.CommitOptions{Amend: true, Author: &object.Signature{Name: "A", Email: "a@e.com", When: time.Now().Add(time.Duration(minutes) * time.Minute)}})
	must(t, err)
}

// numbersOf are the records of the database with their numbers.
func numbersOf(t *testing.T, root string) string {
	t.Helper()
	store, err := database.Open(root, taskFile, nil)
	must(t, err)
	_, err = store.Refresh(nil)
	must(t, err)
	var out []string
	for _, r := range store.Records() {
		out = append(out, strings.TrimSuffix(path.Base(r.Path), ".md")+" "+r.Props["no"].Text)
	}
	slices.Sort(out)
	return strings.Join(out, ", ")
}

func TestPullNumbersRecordsApart(t *testing.T) {
	for _, c := range []struct {
		name         string
		mine, theirs int // when they were made, in minutes
		want         string
	}{
		{"theirs first", 10, 5, "Mine T-3, One T-1, Theirs T-2"},
		{"mine first", 5, 10, "Mine T-2, One T-1, Theirs T-3"},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, b := numberedPair(t)
			addTask(t, b, "Theirs")
			commitLater(t, b, c.theirs)
			push(t, b)
			addTask(t, a, "Mine")
			commitLater(t, a, c.mine)
			got := pull(t, a)
			if !got.AutoMerged || len(got.Renumbered) != 1 || got.Renumbered[0].Number() != "T-3" {
				t.Errorf("got %+v", got)
			}
			if now := numbersOf(t, a); now != c.want {
				t.Errorf("the records are %s, want %s", now, c.want)
			}
			if table := database.SnapshotMarkdown(readTestFile(t, a, taskFile)); !strings.Contains(table, "T-3") {
				t.Errorf("the table is not renewed:\n%s", table)
			}
			if snap, err := Status(a); err != nil || len(snap.Changes) != 0 {
				t.Errorf("something is left to commit: %+v, %v", snap.Changes, err)
			}

			// The other side takes it as it is, and nobody gets T-3 again.
			push(t, a)
			if got := pull(t, b); !got.FastForwarded {
				t.Errorf("got %+v", got)
			}
			addTask(t, b, "Next")
			if now, want := numbersOf(t, b), strings.Replace(c.want, "One", "Next T-4, One", 1); now != want {
				t.Errorf("the records are %s, want %s", now, want)
			}
		})
	}
}

// Numbers that one side had twice itself, and a record that both changed, are
// left alone.
func TestPullKeepsNumbersOfOneSide(t *testing.T) {
	a, b := numberedPair(t)
	addTask(t, b, "Theirs")
	commitFile(t, b, "Tasks/Copy.md", readTestFile(t, b, "Tasks/Theirs.md"), "Copy")
	push(t, b)
	setStatus(t, a, "One", "Done")
	if got := pull(t, a); !got.AutoMerged || len(got.Renumbered) != 0 {
		t.Errorf("got %+v", got)
	}
	if now, want := numbersOf(t, a), "Copy T-2, One T-1, Theirs T-2"; now != want {
		t.Errorf("the records are %s, want %s", now, want)
	}
}

// Another record has to be decided about. The numbers are apart by then, and a
// record that is asked about keeps its own.
func TestPullNumbersRecordsApartWithAConflict(t *testing.T) {
	a, b := numberedPair(t)
	addTask(t, b, "Same")
	setStatus(t, b, "Same", "Done")
	push(t, b)
	addTask(t, a, "Mine")
	commitFile(t, a, "Tasks/Same.md", strings.Replace(readTestFile(t, b, "Tasks/Same.md"), "Done", "Doing", 1), "Same")
	got := pull(t, a)
	if len(got.Conflicts) != 1 || got.Conflicts[0].Path != "Tasks/Same.md" {
		t.Fatalf("got %+v", got)
	}
	// T-2 was on one side twice.
	if now, want := numbersOf(t, a), "Mine T-2, One T-1, Same T-2"; now != want {
		t.Errorf("the records are %s, want %s", now, want)
	}
	must(t, AbortMerge(a, nil))
	if snap, err := Status(a); err != nil || len(snap.Changes) != 0 {
		t.Errorf("something is left: %+v, %v", snap.Changes, err)
	}

	addTask(t, b, "Theirs") // T-3
	commitLater(t, b, 10)
	push(t, b)
	addTask(t, a, "Third") // T-3
	got = pull(t, a)
	if len(got.Conflicts) != 1 || len(got.Renumbered) != 1 {
		t.Fatalf("got %+v", got)
	}
	writeTestFile(t, a, "Tasks/Same.md", got.Conflicts[0].RemoteText)
	_, err := MarkConflictResolved(a, "Tasks/Same.md")
	must(t, err)
	_, err = CommitAll(a, "Merge", "", "Alice", "a@e.com")
	must(t, err)
	if now, want := numbersOf(t, a), "Mine T-2, One T-1, Same T-2, Theirs T-4, Third T-3"; now != want {
		t.Errorf("the records are %s, want %s", now, want)
	}
	if snap, err := Status(a); err != nil || len(snap.Changes) != 0 {
		t.Errorf("something is left to commit: %+v, %v", snap.Changes, err)
	}
}

// A record that the user locked keeps its number, whichever was made first.
func TestPullKeepsTheNumberOfALockedRecord(t *testing.T) {
	a, b := numberedPair(t)
	addTask(t, b, "Theirs")
	commitLater(t, b, 5)
	push(t, b)
	addTask(t, a, "Mine")
	commitLater(t, a, 10)
	got, err := Pull(t.Context(), a, RemoteConfig{Name: "origin"}, "Tasks/Mine.md")
	must(t, err)
	if len(got.Renumbered) != 1 {
		t.Errorf("got %+v", got)
	}
	if now, want := numbersOf(t, a), "Mine T-2, One T-1, Theirs T-3"; now != want {
		t.Errorf("the records are %s, want %s", now, want)
	}
}

// The number of a record that is asked about is known only once the user has
// decided. No other record may have it then.
func TestNumbersAreApartOnceAConflictIsDecided(t *testing.T) {
	for _, c := range []struct {
		name   string
		remote bool // the user takes the record as the remote has it
		locked string
		want   string
	}{
		{"theirs", true, "", "Alpha T-3, Beta T-2, Gamma T-4, One T-1"},
		{"theirs, the other one is locked", true, "Tasks/Gamma.md", "Alpha T-4, Beta T-2, Gamma T-3, One T-1"},
		{"mine", false, "", "Alpha T-4, Beta T-2, Gamma T-3, One T-1"},
		{"mine is locked", false, "Tasks/Alpha.md", "Alpha T-2, Beta T-4, Gamma T-3, One T-1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, b := numberedPair(t)
			addTask(t, a, "Alpha") // T-2
			commitLater(t, a, 2)
			push(t, a)
			addTask(t, b, "Beta") // T-2 as well, and made first
			commitLater(t, b, 1)
			pull(t, b)
			setStatus(t, b, "Alpha", "Done")
			commitLater(t, b, 4)
			push(t, b)
			setStatus(t, a, "Alpha", "Doing")
			commitLater(t, a, 5)
			addTask(t, a, "Gamma") // T-3, which Alpha has there
			commitLater(t, a, 6)
			got := pull(t, a)
			if len(got.Conflicts) != 1 || got.Conflicts[0].Path != "Tasks/Alpha.md" {
				t.Fatalf("got %+v", got)
			}
			text := got.Conflicts[0].LocalText
			if c.remote {
				text = got.Conflicts[0].RemoteText
			}
			writeTestFile(t, a, "Tasks/Alpha.md", text)
			_, err := MarkConflictResolved(a, "Tasks/Alpha.md")
			must(t, err)
			node, err := CommitAll(a, "Merge", "", "", "", c.locked)
			must(t, err)
			if len(node.Renumbered) != 1 || node.Renumbered[0].Number() != "T-4" {
				t.Errorf("renumbered %+v", node.Renumbered)
			}
			if now := numbersOf(t, a); now != c.want {
				t.Errorf("the records are %s, want %s", now, c.want)
			}
			if table := database.SnapshotMarkdown(readTestFile(t, a, taskFile)); !strings.Contains(table, "T-4") {
				t.Errorf("the table is not renewed:\n%s", table)
			}
			if snap, err := Status(a); err != nil || len(snap.Changes) != 0 {
				t.Errorf("something is left to commit: %+v, %v", snap.Changes, err)
			}
			push(t, a)
			if got := pull(t, b); !got.FastForwarded {
				t.Errorf("got %+v", got)
			}
			if now := numbersOf(t, b); now != c.want {
				t.Errorf("the records are %s there, want %s", now, c.want)
			}
		})
	}
}

// One side removed a record that got another number on the other one, and gave
// that number to a new record. The user wants the removed one back.
func TestRecordThatIsTakenBackHasItsOwnNumber(t *testing.T) {
	a, b := numberedPair(t)
	addTask(t, a, "Alpha") // T-2
	commitLater(t, a, 2)
	push(t, a)
	addTask(t, b, "Beta") // T-2 as well, and made first
	commitLater(t, b, 1)
	pull(t, b)
	push(t, b)
	must(t, os.Remove(filepath.Join(a, "Tasks", "Alpha.md")))
	addTask(t, a, "Gamma") // T-3
	commitLater(t, a, 4)
	got := pull(t, a)
	if len(got.Conflicts) != 1 || got.Conflicts[0].Path != "Tasks/Alpha.md" {
		t.Fatalf("got %+v", got)
	}
	_, err := ResolveBinaryConflict(a, "Tasks/Alpha.md", true, func(string) error { return nil })
	must(t, err)

	// A record and its copy, made before the merge is committed, are both from
	// this side and keep the number they have together.
	delta := strings.Replace(readTestFile(t, a, "Tasks/Gamma.md"), "T-3", "T-4", 1)
	writeTestFile(t, a, "Tasks/Delta.md", delta)
	writeTestFile(t, a, "Tasks/Copy.md", delta)
	_, err = CommitAll(a, "Merge", "", "", "")
	must(t, err)
	if now, want := numbersOf(t, a), "Alpha T-3, Beta T-2, Copy T-4, Delta T-4, Gamma T-5, One T-1"; now != want {
		t.Errorf("the records are %s, want %s", now, want)
	}
}

// Two databases list the folder, each with numbers of its own. A record gets a
// new one in both, and is in the commit once.
func TestNumbersOfTwoDatabasesOnceAConflictIsDecided(t *testing.T) {
	a, b := numberedPair(t)
	all := database.NewStore(a, "All.db.md", database.NewDefault("All", database.SourceConfig{Type: database.SourceFolder, Dir: "Tasks"}))
	must(t, all.AddProperty(database.Property{ID: "code", Key: "code", Name: "Code", Type: database.PropUniqueID, UniqueID: &database.UniqueIDConfig{Prefix: "C", Next: 1}}))
	text, err := all.EncodeMarkdown(time.Now())
	must(t, err)
	commitFile(t, a, "All.db.md", text, "All")
	push(t, a)
	pull(t, b)
	add := func(root, title, code string, minutes int) {
		t.Helper()
		addTask(t, root, title)
		rel := "Tasks/" + title + ".md"
		writeTestFile(t, root, rel, strings.Replace(readTestFile(t, root, rel), "---\n", "---\ncode: "+code+"\n", 1))
		realGit(t, root, "commit", "-qa", "--amend", "--no-edit")
		commitLater(t, root, minutes)
	}
	add(b, "Beta", "C-1", 1)
	add(a, "Alpha", "C-1", 2)
	push(t, a)
	pull(t, b) // Alpha gets T-3 and C-2
	setStatus(t, b, "Alpha", "Done")
	commitLater(t, b, 3)
	push(t, b)
	setStatus(t, a, "Alpha", "Doing")
	commitLater(t, a, 4)
	add(a, "Gamma", "C-2", 5) // T-3
	got := pull(t, a)
	if len(got.Conflicts) != 1 {
		t.Fatalf("setup: %+v", got)
	}
	writeTestFile(t, a, "Tasks/Alpha.md", got.Conflicts[0].RemoteText)
	_, err = MarkConflictResolved(a, "Tasks/Alpha.md")
	must(t, err)
	_, err = CommitAll(a, "Merge", "", "", "")
	must(t, err)
	if n := strings.Count(realGit(t, a, "ls-tree", "-r", "--name-only", "HEAD"), "Tasks/Gamma.md"); n != 1 {
		t.Fatalf("the commit lists the record %d times", n)
	}
	realGit(t, a, "fsck", "--full")
	if n := numbersOf(t, a); n != "Alpha T-3, Beta T-2, Gamma T-4, One T-1" || !strings.Contains(readTestFile(t, a, "Tasks/Gamma.md"), "code: C-3") {
		t.Errorf("the numbers are %s, and %q", n, readTestFile(t, a, "Tasks/Gamma.md"))
	}
}
