package spacegit

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/go-git/go-git/v5/plumbing"
)

const taskFile = "Tasks.db.md"

// taskPair is a space on two computers with a database of three records.
func taskPair(t *testing.T) (a, b string) {
	t.Helper()
	a, b = remotePair(t)
	store := database.NewStore(a, taskFile, database.NewDefault("Tasks", database.SourceConfig{Type: database.SourceFolder}))
	for _, title := range []string{"One", "Two", "Three"} {
		_, err := store.CreateRecord(title, map[string]database.Value{"prop_status": database.TextValue("Todo")}, "")
		must(t, err)
	}
	text, err := store.EncodeMarkdown(time.Now())
	must(t, err)
	commitFile(t, a, taskFile, text, "Add tasks")
	push(t, a)
	pull(t, b)
	return a, b
}

// editTasks changes the database as ArcMD does, with its table, and commits.
func editTasks(t *testing.T, root string, edit func(*database.Store) error) {
	t.Helper()
	store, err := database.Open(root, taskFile, nil)
	must(t, err)
	must(t, edit(store))
	text, err := store.EncodeMarkdown(time.Now())
	must(t, err)
	commitFile(t, root, taskFile, text, "Change the tasks")
}

func setStatus(t *testing.T, root, title, status string) {
	t.Helper()
	editTasks(t, root, func(store *database.Store) error {
		if _, err := store.SetCell("Tasks/"+title+".md", "prop_status", database.TextValue(status)); err != nil {
			return err
		}
		return store.FlushRecord("Tasks/" + title + ".md")
	})
}

func addTask(t *testing.T, root, title string) {
	t.Helper()
	editTasks(t, root, func(store *database.Store) error {
		_, err := store.CreateRecord(title, map[string]database.Value{"prop_status": database.TextValue("Todo")}, "")
		return err
	})
}

// rows are the lines of the database's table, without the links.
func rows(t *testing.T, root string) string {
	t.Helper()
	_, table, _ := strings.Cut(database.SnapshotMarkdown(readTestFile(t, root, taskFile)), "| --- |\n")
	var out []string
	for _, line := range strings.Split(table, "\n") {
		cells := strings.Split(line, "|")
		name, _, _ := strings.Cut(strings.TrimPrefix(strings.TrimSpace(cells[1]), "["), "]")
		out = append(out, name+" "+strings.TrimSpace(cells[2]))
	}
	return strings.Join(out, ", ")
}

// Two people who change records next to each other change lines next to each
// other in the database's table. That is nothing to ask about.
func TestPullOfADatabaseAsksOnlyAboutRecords(t *testing.T) {
	a, b := taskPair(t)
	setStatus(t, b, "Two", "Done")
	push(t, b)
	setStatus(t, a, "Three", "Doing")
	if got := pull(t, a); !got.AutoMerged || len(got.Conflicts) != 0 {
		t.Fatalf("expected no question, got %+v", got)
	}
	if got, want := rows(t, a), "One Todo, Two Done, Three Doing"; got != want {
		t.Fatalf("the table has %q, want %q", got, want)
	}
	push(t, a)
	pull(t, b)

	// The same record: the one question is about its file, and the table has
	// what was decided there.
	setStatus(t, b, "One", "Done")
	push(t, b)
	setStatus(t, a, "One", "Doing")
	got := pull(t, a)
	if len(got.Conflicts) != 1 || got.Conflicts[0].Path != "Tasks/One.md" {
		t.Fatalf("expected one question about the record, got %+v", got.Conflicts)
	}
	writeTestFile(t, a, "Tasks/One.md", got.Conflicts[0].RemoteText)
	_, err := MarkConflictResolved(a, "Tasks/One.md")
	must(t, err)
	_, err = CommitAll(a, "Merge", "", "Alice", "a@e.com")
	must(t, err)
	if got, want := rows(t, a), "One Done, Two Done, Three Doing"; got != want {
		t.Fatalf("the table has %q, want %q", got, want)
	}
	if snap, err := Status(a); err != nil || len(snap.Changes) != 0 {
		t.Fatalf("something is left to commit: %+v, %v", snap.Changes, err)
	}
}

// Another program commits while a pull puts the records together. That is taken
// back, and so is the table, which nobody changed.
func TestPullOfADatabaseThatIsTakenBack(t *testing.T) {
	for name, title := range map[string]string{"their table": "Work", "its own": ""} {
		t.Run(name, func(t *testing.T) {
			a, b := taskPair(t)
			setStatus(t, b, "Two", "Done")
			if title != "" {
				commitFile(t, b, taskFile, strings.Replace(readTestFile(t, b, taskFile), `"title": "Tasks"`, `"title": "`+title+`"`, 1), "Rename")
			}
			push(t, b)
			setStatus(t, a, "Three", "Doing")
			was := map[string]string{taskFile: "", "Tasks/Two.md": "", "Tasks/Three.md": ""}
			for rel := range was {
				was[rel] = readTestFile(t, a, rel)
			}
			must(t, Fetch(t.Context(), a, RemoteConfig{Name: "origin"}))

			repo, wt, err := openTree(a)
			must(t, err)
			head, err := repo.Head()
			must(t, err)
			ref, err := repo.Reference("refs/remotes/origin/main", true)
			must(t, err)
			local, err := repo.CommitObject(head.Hash())
			must(t, err)
			theirs, err := repo.CommitObject(ref.Hash())
			must(t, err)
			base, err := commitFiles(repo, mergeBase(repo, head.Hash(), reachable(repo, a+"\x00theirs", []plumbing.Hash{ref.Hash()})).Hash)
			must(t, err)
			must(t, repo.Storer.SetReference(plumbing.NewHashReference(head.Name(), local.ParentHashes[0])))
			if _, err := mergeCommits(a, repo, wt, base, local, theirs, "origin/main", "Merge origin/main"); !errors.Is(err, ErrBranchMoved) {
				t.Fatalf("got %v", err)
			}
			must(t, repo.Storer.SetReference(head))
			for rel, text := range was {
				if got := readTestFile(t, a, rel); got != text {
					t.Errorf("%s has %q, before the pull it had %q", rel, got, text)
				}
			}
			if snap, err := Status(a); err != nil || len(snap.Changes) != 0 {
				t.Fatalf("something is left to commit: %+v, %v", snap.Changes, err)
			}
		})
	}
}

// A record each has its place in the order of the rows, and nobody is asked
// where that is.
func TestPullOfADatabaseWithARecordFromEach(t *testing.T) {
	a, b := taskPair(t)
	addTask(t, b, "Theirs")
	push(t, b)
	addTask(t, a, "Mine")
	if got := pull(t, a); !got.AutoMerged || len(got.Conflicts) != 0 {
		t.Fatalf("expected no question, got %+v", got)
	}
	if got, want := rows(t, a), "One Todo, Two Todo, Three Todo, Mine Todo, Theirs Todo"; got != want {
		t.Fatalf("the table has %q, want %q", got, want)
	}
	db, err := database.DecodeDatabaseMarkdown(readTestFile(t, a, taskFile))
	must(t, err)
	if got, want := strings.Join(db.Views[0].ManualOrder, " "), "Tasks/One.md Tasks/Two.md Tasks/Three.md Tasks/Mine.md Tasks/Theirs.md"; got != want {
		t.Fatalf("the order is %q, want %q", got, want)
	}
}

// What both changed about the database itself is still asked. It is taken
// whole where the changes of both, put together, would be no database.
func TestPullOfADatabaseAsksAboutItsSchema(t *testing.T) {
	for name, c := range map[string]struct {
		local, remote [2]string
		whole         bool
	}{
		"the same":     {local: [2]string{`"title": "Tasks"`, `"title": "To do"`}, remote: [2]string{`"title": "Tasks"`, `"title": "Work"`}},
		"one key each": {local: [2]string{`"key": "date"`, `"key": "kind"`}, remote: [2]string{`"key": "tags"`, `"key": "kind"`}, whole: true},
	} {
		t.Run(name, func(t *testing.T) {
			a, b := taskPair(t)
			was := readTestFile(t, a, taskFile)
			change := func(root string, to [2]string) {
				t.Helper()
				if strings.Count(was, to[0]) != 1 {
					t.Fatalf("expected %q once in %q", to[0], was)
				}
				commitFile(t, root, taskFile, strings.Replace(was, to[0], to[1], 1), "Change the schema")
			}
			change(b, c.remote)
			push(t, b)
			change(a, c.local)
			got := pull(t, a)
			if len(got.Conflicts) != 1 || got.Conflicts[0].Path != taskFile || got.Conflicts[0].Binary != c.whole {
				t.Fatalf("expected a question about the database, got %+v", got)
			}
		})
	}
}

// addColumn adds a column with a value for one record, as "+ 新建属性" does,
// and calls it name then.
func addColumn(name string, kind database.PropertyType, record, value string) func(*database.Store) error {
	return func(store *database.Store) error {
		p := database.Property{ID: "prop_" + database.NewID()[:8], Key: database.UniquePropertyKey(store.Database(), "文本"), Name: "文本", Type: kind}
		if kind == database.PropSelect {
			p.Options = []database.SelectOption{{ID: "opt_" + database.NewID()[:8], Name: value, Color: "gray"}}
		}
		if err := store.AddProperty(p); err != nil {
			return err
		}
		p.Name = name
		if _, err := store.UpdateProperty(p); err != nil {
			return err
		}
		rel := "Tasks/" + record + ".md"
		if _, err := store.SetCell(rel, p.ID, database.CoerceValue(p, database.TextValue(value))); err != nil {
			return err
		}
		return store.FlushRecord(rel)
	}
}

// columnsOf are the values of the columns that were added, as the user sees them.
func columnsOf(t *testing.T, root string) string {
	t.Helper()
	store, err := database.Open(root, taskFile, nil)
	must(t, err)
	_, err = store.Refresh(nil)
	must(t, err)
	var out []string
	for _, p := range store.Database().Properties {
		if !strings.HasPrefix(p.Key, "文本") {
			continue
		}
		var values []string
		for _, r := range store.Records() {
			if v := r.ValueFor(p); !v.IsEmpty() {
				values = append(values, r.Title+" "+database.FormatValue(p, v))
			}
		}
		slices.Sort(values)
		out = append(out, p.Name+": "+strings.Join(values, ", "))
	}
	return strings.Join(out, "; ")
}

// The records are files that have their values by the key of the column. Two
// columns with one key are the same column where they are called the same, and
// else the user has to decide: a value would stand in the other column.
func TestPullOfColumnsWithOneKey(t *testing.T) {
	for _, kind := range []database.PropertyType{database.PropText, database.PropSelect} {
		t.Run(string(kind), func(t *testing.T) {
			a, b := taskPair(t)
			editTasks(t, b, addColumn("负责人", kind, "Two", "林晓"))
			push(t, b)
			editTasks(t, a, addColumn("负责人", kind, "One", "周远"))
			if got := pull(t, a); len(got.Conflicts) > 0 {
				t.Fatalf("the user is asked about %+v", got.Conflicts)
			}
			if got := columnsOf(t, a); got != "负责人: One 周远, Two 林晓" {
				t.Errorf("the columns are %s", got)
			}
		})
	}
	t.Run("two names", func(t *testing.T) {
		a, b := taskPair(t)
		editTasks(t, b, addColumn("截止", database.PropText, "Two", "下周五"))
		push(t, b)
		editTasks(t, a, addColumn("负责人", database.PropText, "One", "周远"))
		if got := pull(t, a); len(got.Conflicts) != 1 || got.Conflicts[0].Path != taskFile {
			t.Errorf("the user is asked about %+v, and the columns are %s", got.Conflicts, columnsOf(t, a))
		}
	})
}

// One side deleted a column, and the other one made a record with a value in it.
func TestPullOfADeletedColumnWithANewValue(t *testing.T) {
	for _, written := range []bool{true, false} {
		a, b := taskPair(t)
		editTasks(t, a, addColumn("负责人", database.PropText, "One", "周远"))
		push(t, a)
		pull(t, b)
		column := func(store *database.Store) string {
			ps := store.Database().Properties
			return ps[slices.IndexFunc(ps, func(p database.Property) bool { return p.Name == "负责人" })].ID
		}
		editTasks(t, a, func(store *database.Store) error {
			_, err := store.DeleteProperty(column(store))
			return err
		})
		editTasks(t, b, func(store *database.Store) error {
			values := map[string]database.Value{}
			if written {
				values[column(store)] = database.TextValue("林晓")
			}
			_, err := store.CreateRecord("Four", values, "")
			return err
		})
		push(t, b)
		if got := pull(t, a); (len(got.Conflicts) == 1) != written {
			t.Errorf("a value was written: %v, and the user is asked about %+v", written, got.Conflicts)
		}
	}
}
