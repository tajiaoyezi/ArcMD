package spacegit

import (
	"path"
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
