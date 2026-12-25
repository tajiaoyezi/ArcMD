package vault

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestMovesPath(t *testing.T) {
	moves := Moves{{"Work/Tasks.db.md", "Job/Plan.db.md"}, {"Work/Tasks", "Job/Plan"}}
	for rel, want := range map[string]string{
		"Work/Tasks.db.md":    "Job/Plan.db.md",
		"Work/Tasks":          "Job/Plan",
		"Work/Tasks/a/b.md":   "Job/Plan/a/b.md",
		"Work/Tasks 2/a.md":   "Work/Tasks 2/a.md",
		"Work/Tasks.md":       "Work/Tasks.md",
		"Work":                "Work",
		"Deep/Work/Tasks/a":   "Deep/Work/Tasks/a",
		"":                    "",
		"Work/Tasks.db.md.md": "Work/Tasks.db.md.md",
	} {
		got, moved := moves.Path(rel)
		if got != want || moved != (rel != want) {
			t.Errorf("Path(%q) = %q, %v", rel, got, moved)
		}
		if back, _ := moves.Back().Path(got); back != rel {
			t.Errorf("%q came back as %q", rel, back)
		}
	}
}

// What moved together does not move twice, whatever the names there.
func TestMovesTogether(t *testing.T) {
	moves := Moves{{"Work/Tasks", "Tasks"}, {"Tasks", "Tasks 2"}, {"Notes", "Notes"}}
	for rel, want := range map[string]string{"Work/Tasks/a.md": "Tasks/a.md", "Tasks/a.md": "Tasks 2/a.md", "Notes/a.md": "Notes/a.md"} {
		got, moved := moves.Path(rel)
		if got != want || !moved {
			t.Errorf("Path(%q) = %q, %v", rel, got, moved)
		}
		if back, _ := moves.Back().Path(got); back != rel {
			t.Errorf("%q came back as %q", rel, back)
		}
	}
}

func TestRecordsDir(t *testing.T) {
	for rel, want := range map[string]string{"Work/Tasks.db.md": "Work/Tasks", "Tasks.DB.md": "Tasks", "Work/Tasks.md": "", "Work/Tasks": "", ".db.md": ""} {
		if got := RecordsDir(rel); got != want {
			t.Errorf("RecordsDir(%q) = %q", rel, got)
		}
	}
}

// moveFiles makes the files in a new vault and returns it with a function
// that lists what is in a vault.
func moveFiles(t *testing.T, files ...string) (root string, list func(root string) []string) {
	t.Helper()
	root = t.TempDir()
	for _, rel := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(rel), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root, func(root string) (out []string) {
		t.Helper()
		err := filepath.WalkDir(root, func(p string, e os.DirEntry, err error) error {
			if err == nil && !e.IsDir() {
				rel, _ := filepath.Rel(root, p)
				out = append(out, filepath.ToSlash(rel))
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
}

// A file and its folder go together, and stay together where one of them
// can't go.
func TestMoveAll(t *testing.T) {
	root, list := moveFiles(t, "Tasks.db.md", "Tasks/a.md", "Work/keep.md", "Work/Plan/other.md")
	was := list(root)
	for _, moves := range []Moves{
		{{"Tasks.db.md", "Work/Plan.db.md"}, {"Tasks", "Work/Plan"}},        // the folder's name is taken
		{{"Tasks", "Work/Tasks"}, {"Tasks.db.md", "Work/keep.md"}},          // the file's name is taken
		{{"Tasks.db.md", "Work/Tasks.db.md"}, {"Missing", "Work/Tasks"}},    // there is no folder
		{{"Tasks.db.md", "Work/Tasks.db.md"}, {"Tasks", "../Tasks"}},        // out of the vault
		{{"Tasks.db.md", "Work/Tasks.db.md"}, {"Tasks", "Work/Nowhere/It"}}, // no such place
	} {
		if err := MoveAll(root, moves); err == nil {
			t.Errorf("moved %v", moves)
		}
		if got := list(root); !slices.Equal(got, was) {
			t.Fatalf("after %v there are %q", moves, got)
		}
	}
	if err := MoveAll(root, Moves{{"Tasks.db.md", "Work/Plan.db.md"}, {"Tasks", "Work/Plan"}}); !errors.Is(err, ErrExists) {
		t.Errorf("a taken name gives %v", err)
	}
	if err := MoveAll(root, Moves{{"Tasks.db.md", "Work/Tasks.db.md"}, {"Tasks", "Work/Tasks"}}); err != nil {
		t.Fatal(err)
	}
	if got, want := list(root), []string{"Work/Plan/other.md", "Work/Tasks/a.md", "Work/Tasks.db.md", "Work/keep.md"}; !slices.Equal(got, want) {
		t.Errorf("there are %q", got)
	}
}

// A name that is taken in the other vault gives a file and its folder the
// same number, so that they still belong together.
func TestMoveAllTo(t *testing.T) {
	for _, tc := range []struct {
		name string
		has  []string
		want string
	}{
		{"free", []string{"Work/x.md"}, "Work/Tasks"},
		{"file taken", []string{"Work/Tasks.db.md"}, "Work/Tasks 2"},
		{"folder taken", []string{"Work/Tasks/b.md"}, "Work/Tasks 2"},
		{"both taken in turn", []string{"Work/Tasks.db.md", "Work/Tasks 2/b.md", "Work/Tasks 3.db.md"}, "Work/Tasks 4"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			from, list := moveFiles(t, "Tasks.db.md", "Tasks/a.md")
			to, _ := moveFiles(t, tc.has...)
			moves := Moves{{"Tasks.db.md", "Work/Tasks.db.md"}, {"Tasks", "Work/Tasks"}}
			done, copied, err := moveAllTo(from, moves, to)
			if err != nil || copied {
				t.Fatal(done, copied, err)
			}
			if want := (Moves{{"Tasks.db.md", tc.want + ".db.md"}, {"Tasks", tc.want}}); !slices.Equal(done, want) {
				t.Errorf("they went to %v", done)
			}
			if got := list(from); len(got) != 0 {
				t.Errorf("%q stayed", got)
			}
			want := append([]string{tc.want + "/a.md", tc.want + ".db.md"}, tc.has...)
			got := list(to)
			slices.Sort(want)
			slices.Sort(got)
			if !slices.Equal(got, want) {
				t.Errorf("there are %q", got)
			}
		})
	}
	from, list := moveFiles(t, "Tasks.db.md", "Tasks/a.md")
	to, _ := moveFiles(t)
	was := list(from)
	for _, moves := range []Moves{
		{{"Tasks.db.md", "Tasks.db.md"}, {"Missing", "Missing"}},
		{{"Tasks.db.md", "Tasks.db.md"}, {"Tasks", "Nowhere/Tasks"}},
		{{"Tasks.db.md", "Tasks.db.md"}, {"Tasks", "../Tasks"}},
	} {
		if done, _, err := moveAllTo(from, moves, to); err == nil {
			t.Errorf("moved %v", done)
		}
		if got := list(from); !slices.Equal(got, was) || len(list(to)) != 0 {
			t.Fatalf("after %v there are %q and %q", moves, got, list(to))
		}
	}
}

// A database and the folder of its records get a new name or place together.
func TestDatabaseTakesItsRecords(t *testing.T) {
	files := []string{"Work/Tasks.db.md", "Work/Tasks/a.md", "Work/Tasks/sub/b.md", "Work/Plan/other.md", "Work/Notes.md", "Work/Notes/c.md", "Deep/x.md", "Alone.db.md"}
	for _, tc := range []struct {
		name string
		move func(root string) (string, error)
		to   string // empty where it can't
		gone string
		want []string
	}{
		{"renamed", func(root string) (string, error) { return Rename(root, "Work/Tasks.db.md", "Goals") }, "Work/Goals.db.md", "Work/Tasks", []string{"Work/Goals.db.md", "Work/Goals/a.md", "Work/Goals/sub/b.md"}},
		{"another case", func(root string) (string, error) { return Rename(root, "Work/Tasks.db.md", "tasks") }, "Work/tasks.db.md", "", []string{"Work/tasks.db.md", "Work/tasks/a.md", "Work/tasks/sub/b.md"}},
		{"the same name", func(root string) (string, error) { return Rename(root, "Work/Tasks.db.md", "Tasks") }, "Work/Tasks.db.md", "", []string{"Work/Tasks.db.md", "Work/Tasks/a.md"}},
		{"a folder with the name", func(root string) (string, error) { return Rename(root, "Work/Tasks.db.md", "Plan") }, "", "", nil},
		{"moved", func(root string) (string, error) { return Move(root, "Work/Tasks.db.md", "Deep") }, "Deep/Tasks.db.md", "Work/Tasks", []string{"Deep/Tasks.db.md", "Deep/Tasks/a.md", "Deep/Tasks/sub/b.md"}},
		{"to the root", func(root string) (string, error) { return Move(root, "Work/Tasks.db.md", "") }, "Tasks.db.md", "Work/Tasks", []string{"Tasks.db.md", "Tasks/a.md", "Tasks/sub/b.md"}},
		{"into its records", func(root string) (string, error) { return Move(root, "Work/Tasks.db.md", "Work/Tasks/sub") }, "", "", nil},
		{"without records", func(root string) (string, error) { return Move(root, "Alone.db.md", "Deep") }, "Deep/Alone.db.md", "Alone.db.md", []string{"Deep/Alone.db.md"}},
		{"a note beside a folder", func(root string) (string, error) { return Rename(root, "Work/Notes.md", "Ideas") }, "Work/Ideas.md", "Work/Notes.md", []string{"Work/Ideas.md", "Work/Notes/c.md"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, list := moveFiles(t, files...)
			was := list(root)
			to, err := tc.move(root)
			got := list(root)
			if tc.to == "" {
				if err == nil || !slices.Equal(got, was) {
					t.Fatalf("it went to %q, there are %q", to, got)
				}
				return
			}
			if err != nil || to != tc.to || len(got) != len(was) {
				t.Fatalf("it went to %q: %v, there are %q", to, err, got)
			}
			for _, rel := range tc.want {
				if !slices.Contains(got, rel) {
					t.Errorf("there is no %s in %q", rel, got)
				}
			}
			if tc.gone != "" {
				if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(tc.gone))); !os.IsNotExist(err) {
					t.Errorf("%s stayed: %v", tc.gone, err)
				}
			}
		})
	}
	from, list := moveFiles(t, files...)
	to, _ := moveFiles(t, "Work/Tasks/theirs.md")
	dest, copied, err := MoveTo(from, "Work/Tasks.db.md", to, "Work")
	if err != nil || copied || dest != "Work/Tasks 2.db.md" {
		t.Fatal(dest, copied, err)
	}
	if got, want := list(to), []string{"Work/Tasks/theirs.md", "Work/Tasks 2/a.md", "Work/Tasks 2/sub/b.md", "Work/Tasks 2.db.md"}; len(got) != len(want) || slices.ContainsFunc(want, func(rel string) bool { return !slices.Contains(got, rel) }) {
		t.Errorf("there are %q", got)
	}
	if got := list(from); len(got) != len(files)-3 {
		t.Errorf("%q stayed", got)
	}
}

func TestRewriteAll(t *testing.T) {
	root := t.TempDir()
	var docs []string
	for i := range 30 {
		rel := fmt.Sprintf("In/%d.md", i)
		if err := Write(root, rel, fmt.Sprintf("old %d", i%3)); err != nil {
			t.Fatal(err)
		}
		docs = append(docs, rel)
	}
	docs = append(docs, "missing.md")
	is0 := func(text string) bool { return strings.HasSuffix(text, "0") }
	found := WithText(root, docs, is0)
	if len(found) != 10 || !slices.IsSortedFunc(found, func(a, b string) int { return slices.Index(docs, a) - slices.Index(docs, b) }) {
		t.Errorf("found %q", found)
	}
	changed, failed := RewriteAll(root, docs, func(text string) string {
		if is0(text) {
			return "new"
		}
		return text
	})
	if changed != 10 || len(failed) != 1 || !errors.Is(failed["missing.md"], os.ErrNotExist) {
		t.Errorf("changed %d, failed %v", changed, failed)
	}
	for i, rel := range docs[:30] {
		want := fmt.Sprintf("old %d", i%3)
		if i%3 == 0 {
			want = "new"
		}
		if text, err := Read(root, rel); err != nil || text != want {
			t.Errorf("%s has %q, %v", rel, text, err)
		}
	}
}
