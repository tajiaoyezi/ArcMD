package database

import (
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Ciao1019/ArcMD/internal/vault"
)

var tasksToPlan = Moved{
	Moves:  vault.Moves{{From: "Work/Tasks.db.md", To: "Job/Plan.db.md"}, {From: "Work/Tasks", To: "Job/Plan"}},
	Titles: map[string]string{"Tasks": "Job/Plan.db.md"},
}

func TestMovedReferences(t *testing.T) {
	for ref, want := range map[string]string{
		"Work/Tasks.db.md":                     "Job/Plan.db.md",
		filepath.FromSlash("Work/Tasks.db.md"): "Job/Plan.db.md",
		"Work/Tasks":                           "Job/Plan",
		"Tasks":                                "Job/Plan.db.md",
		"Tasks.db.md":                          "Tasks.db.md",
		"Work/Tasks 2":                         "Work/Tasks 2",
		"Other":                                "Other",
		"Work/Tasks/Sub":                       "Job/Plan/Sub",
		"Work/Goals.db.md":                     "Work/Goals.db.md",
		"Tasks/Tasks.db.md":                    "Tasks/Tasks.db.md",
		"":                                     "",
	} {
		if got := tasksToPlan.Target(ref); got != want {
			t.Errorf("the database %q is %q, not %q", ref, got, want)
		}
	}
	for ref, want := range map[string]string{
		"Work/Tasks/a":                    "Job/Plan/a",
		"Work/Tasks/a.md":                 "Job/Plan/a.md",
		"Work/Tasks/sub/a":                "Job/Plan/sub/a",
		"[[Work/Tasks/a]]":                "[[Job/Plan/a]]",
		"[[Work/Tasks/a.md|First]]":       "[[Job/Plan/a.md|First]]",
		"[[Work/Tasks/a#Later|Then]]":     "[[Job/Plan/a#Later|Then]]",
		"a":                               "a",
		"[[a]]":                           "[[a]]",
		"[[Work/Tasks 2/a]]":              "[[Work/Tasks 2/a]]",
		"[[Other#Work/Tasks/a]]":          "[[Other#Work/Tasks/a]]",
		"[[Work/Tasks/a":                  "[[Work/Tasks/a",
		"see Work/Tasks/a":                "see Work/Tasks/a",
		"[[Work/Tasks/a]] [[Work/Tasks]]": "[[Work/Tasks/a]] [[Work/Tasks]]",
	} {
		if got := tasksToPlan.record(ref); got != want {
			t.Errorf("the record %q is %q, not %q", ref, got, want)
		}
	}
}

// followed is a database that knows others by path in every place there is.
func followed() *Database {
	db := NewDefault("Goals", SourceConfig{Type: SourceFolder, Dir: "Work/Tasks"})
	db.Properties = append(db.Properties,
		Property{ID: "p_tasks", Key: "tasks", Name: "Tasks", Type: PropRelation, Relation: &RelationConfig{TargetDB: "Work/Tasks.db.md"}},
		Property{ID: "p_named", Key: "named", Name: "Named", Type: PropRelation, Relation: &RelationConfig{TargetDB: "Tasks"}},
		Property{ID: "p_note", Key: "note", Name: "Note", Type: PropText},
	)
	task, note := ListValue("Work/Tasks/a", "Other/b"), TextValue("Work/Tasks/a")
	v := &db.Views[0]
	v.ManualOrder = []string{"Work/Tasks/b.md", "Work/Tasks/a.md", "Else/c.md"}
	rules := []FilterRule{{PropertyID: "p_tasks", Op: OpContains, Value: task.Clone()}, {PropertyID: "p_note", Op: OpContains, Value: note}}
	v.Filter = &FilterGroup{Rules: slices.Clone(rules), Groups: []FilterGroup{{Rules: []FilterRule{{PropertyID: "p_tasks", Op: OpContains, Value: TextValue("Work/Tasks/a")}}}}}
	v.Colors = []ColorRule{{ID: "c1", Color: "red", Filter: FilterGroup{Rules: slices.Clone(rules)}}}
	v.Group = &GroupConfig{PropertyID: "p_tasks", Order: []string{"Work/Tasks/a", "Else/c"}, Collapsed: []string{"Work/Tasks/a"}}
	v.Board = &BoardViewConfig{SubGroup: &GroupConfig{PropertyID: "p_note", Order: []string{"Work/Tasks/a"}}}
	first := task.Clone()
	v.Form = &FormViewConfig{Fields: []FormFieldConfig{{PropertyID: "p_tasks", Default: &first}}}
	db.Templates = []Template{{ID: "t1", Name: "One", Props: map[string]Value{"p_tasks": task.Clone(), "p_note": note}}}
	db.InlineRows = []*Record{{ID: "r1", Title: "One", Props: map[string]Value{"p_tasks": task.Clone(), "p_note": note}}}
	return db
}

func TestDatabaseFollow(t *testing.T) {
	db := followed()
	was := db.Clone()
	if db.Follow("Goals.db.md", Moved{Moves: vault.Moves{{From: "Work/Tas", To: "Elsewhere"}}}) || db.Digest() != was.Digest() {
		t.Error("another move changed it")
	}
	if !db.Follow("Goals.db.md", tasksToPlan) || db.Title != "Goals" {
		t.Fatal("nothing changed")
	}
	if got := []string{db.Properties[len(db.Properties)-3].Relation.TargetDB, db.Properties[len(db.Properties)-2].Relation.TargetDB, db.Source.Dir}; !slices.Equal(got, []string{"Job/Plan.db.md", "Job/Plan.db.md", "Job/Plan"}) {
		t.Errorf("the databases and the folder are %q", got)
	}
	v := db.Views[0]
	if !slices.Equal(v.ManualOrder, []string{"Job/Plan/b.md", "Job/Plan/a.md", "Else/c.md"}) {
		t.Errorf("the order is %q", v.ManualOrder)
	}
	task := []string{"Job/Plan/a", "Other/b"}
	for name, val := range map[string]Value{
		"filter":   v.Filter.Rules[0].Value,
		"colour":   v.Colors[0].Filter.Rules[0].Value,
		"default":  *v.Form.Fields[0].Default,
		"template": db.Templates[0].Props["p_tasks"],
		"row":      db.InlineRows[0].Props["p_tasks"],
	} {
		if !slices.Equal(val.List, task) {
			t.Errorf("the %s has %q", name, val.List)
		}
	}
	if got := v.Filter.Groups[0].Rules[0].Value.Text; got != "Job/Plan/a" {
		t.Errorf("the inner filter has %q", got)
	}
	if !slices.Equal(v.Group.Order, []string{"Job/Plan/a", "Else/c"}) || !slices.Equal(v.Group.Collapsed, []string{"Job/Plan/a"}) {
		t.Errorf("the groups are %+v", v.Group)
	}
	// What only looks like a record is text.
	for name, got := range map[string]string{
		"filter":   v.Filter.Rules[1].Value.Text,
		"colour":   v.Colors[0].Filter.Rules[1].Value.Text,
		"group":    v.Board.SubGroup.Order[0],
		"template": db.Templates[0].Props["p_note"].Text,
		"row":      db.InlineRows[0].Props["p_note"].Text,
	} {
		if got != "Work/Tasks/a" {
			t.Errorf("the text in the %s is %q", name, got)
		}
	}
	if db.Follow("Goals.db.md", tasksToPlan) {
		t.Error("the same move changed it again")
	}
	db.Follow("Goals.db.md", Moved{Moves: tasksToPlan.Moves.Back()})
	was.Properties[len(was.Properties)-2].Relation.TargetDB = "Work/Tasks.db.md" // its title led there
	if db.Digest() != was.Digest() {
		t.Error("the way back gives another database")
	}
	if new(Database).Follow("", tasksToPlan) || (*Database)(nil).Follow("", tasksToPlan) {
		t.Error("an empty database changed")
	}
	// A database has the title of its file, or one of its own.
	for title, want := range map[string]string{"Tasks": "Plan", "Team": "Team"} {
		moved := &Database{Title: title}
		if changed := moved.Follow("Work/Tasks.db.md", tasksToPlan); moved.Title != want || changed != (title != want) {
			t.Errorf("the title %q is %q", title, moved.Title)
		}
	}
}

// Undo and redo of what was done before a database moved find its records
// under their names now, and don't bring the old names back.
func TestUndoAfterDatabaseMoved(t *testing.T) {
	root := t.TempDir()
	db := NewDefault("Tasks", SourceConfig{Type: SourceFolder})
	db.Properties = append(db.Properties, Property{ID: "p_next", Key: "next", Name: "Next", Type: PropRelation, Relation: &RelationConfig{TargetDB: "Work/Tasks.db.md"}})
	for rel, text := range map[string]string{"Work/Tasks/a.md": "# a\n", "Work/Tasks/b.md": "# b\n"} {
		if err := vault.Write(root, rel, text); err != nil {
			t.Fatal(err)
		}
	}
	s := NewStore(root, "Work/Tasks.db.md", db)
	if _, err := s.Refresh(nil); err != nil {
		t.Fatal(err)
	}
	view := db.Views[0].ID
	must := func(paths []string, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(nil, s.SetManualOrder(view, []string{"Work/Tasks/b.md", "Work/Tasks/a.md"}))
	must(s.SetCell("Work/Tasks/a.md", "p_next", ListValue("Work/Tasks/b")))
	must(s.SetCell("Work/Tasks/a.md", "p_next", ListValue("Work/Tasks/a")))
	must(nil, s.SetManualOrder(view, []string{"Work/Tasks/a.md", "Work/Tasks/b.md"}))

	move := func(m Moved) {
		t.Helper()
		rev := s.Revision()
		if !s.Follow(root, m) || s.Revision() == rev {
			t.Fatal("nothing changed")
		}
	}
	check := func(what, dir, next string, order ...string) {
		t.Helper()
		got := s.Database()
		for i := range order {
			order[i] = dir + "/" + order[i] + ".md"
		}
		if !slices.Equal(got.Views[0].ManualOrder, order) {
			t.Errorf("%s: the order is %q", what, got.Views[0].ManualOrder)
		}
		if target := got.Properties[len(got.Properties)-1].Relation.TargetDB; target != dir+".db.md" {
			t.Errorf("%s: the relation has %q", what, target)
		}
		var want []string
		if next != "" {
			want = []string{dir + "/" + next}
		}
		if rec := s.Record(dir + "/a.md"); rec == nil || !slices.Equal(rec.Props["p_next"].List, want) {
			t.Errorf("%s: the record is %+v", what, rec)
		}
	}
	step := func(name string, run func() ([]string, bool)) []string {
		t.Helper()
		paths, ok := run()
		if !ok {
			t.Fatalf("no %s", name)
		}
		return paths
	}
	move(tasksToPlan)
	check("moved", "Job/Plan", "a", "a", "b")
	step("undo", s.Undo)
	check("undone 1", "Job/Plan", "a", "b", "a")
	if paths := step("undo", s.Undo); !slices.Equal(paths, []string{"Job/Plan/a.md"}) {
		t.Errorf("undo wrote %q", paths)
	}
	check("undone 2", "Job/Plan", "b", "b", "a")
	again := Moved{Moves: vault.Moves{{From: "Job/Plan.db.md", To: "Done.db.md"}, {From: "Job/Plan", To: "Done"}}}
	move(again)
	check("moved again", "Done", "b", "b", "a")
	step("undo", s.Undo)
	check("undone 3", "Done", "", "b", "a")
	step("redo", s.Redo)
	step("redo", s.Redo)
	check("redone", "Done", "a", "b", "a")
	step("redo", s.Redo)
	check("all redone", "Done", "a", "a", "b")
	// Edits after the moves are steps like any other.
	must(s.SetCell("Done/a.md", "p_next", Value{}))
	check("edited", "Done", "", "a", "b")
	step("undo", s.Undo)
	check("edit undone", "Done", "a", "a", "b")
}

// A card that was dragged on a board after a rename goes back itself: a record
// that had its name before stays as it is.
func TestUndoOfADragAfterARename(t *testing.T) {
	db := NewDefault("Tasks", SourceConfig{Type: SourceFolder})
	db.Properties = append(db.Properties, Property{ID: "p_note", Key: "note", Name: "Note", Type: PropText})
	root := t.TempDir()
	for _, name := range []string{"a", "b"} {
		if err := vault.Write(root, "Tasks/"+name+".md", "---\nnote: "+name+"\n---\n# "+name+"\n"); err != nil {
			t.Fatal(err)
		}
	}
	s := NewStore(root, "Tasks.db.md", db)
	if _, err := s.Refresh(nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetCell("Tasks/a.md", "p_note", TextValue("first")); err != nil {
		t.Fatal(err)
	}
	s.Follow(root, Moved{Moves: vault.Moves{{From: "Tasks/a.md", To: "Tasks/c.md"}}})
	s.Follow(root, Moved{Moves: vault.Moves{{From: "Tasks/b.md", To: "Tasks/a.md"}}})
	view := db.Views[0].ID
	if _, err := s.SetCellsAndManualOrder([]CellEdit{{RecordID: "Tasks/a.md", PropID: "p_note", Value: TextValue("dragged")}}, view, []string{"Tasks/a.md", "Tasks/c.md"}); err != nil {
		t.Fatal(err)
	}
	check := func(what, a, c string, order ...string) {
		t.Helper()
		if got := []string{s.Record("Tasks/a.md").Props["p_note"].Text, s.Record("Tasks/c.md").Props["p_note"].Text}; !slices.Equal(got, []string{a, c}) {
			t.Errorf("%s: the notes are %q", what, got)
		}
		if got := s.Database().Views[0].ManualOrder; !slices.Equal(got, order) {
			t.Errorf("%s: the order is %q", what, got)
		}
	}
	check("dragged", "dragged", "first", "Tasks/a.md", "Tasks/c.md")
	if paths, _ := s.Undo(); !slices.Equal(paths, []string{"Tasks/a.md"}) {
		t.Errorf("undo wrote %q", paths)
	}
	check("undone", "b", "first")
	s.Undo()
	check("all undone", "b", "a")
	s.Redo()
	if paths, _ := s.Redo(); !slices.Equal(paths, []string{"Tasks/a.md"}) {
		t.Errorf("redo wrote %q", paths)
	}
	check("done again", "dragged", "first", "Tasks/a.md", "Tasks/c.md")
}

type noRelations struct{}

func (noRelations) ResolveDatabase(string, string) (*Database, []*Record, error) {
	return nil, nil, nil
}

// Two databases go to another space together, and one gets the name that the
// other had: every name changes once, also in the steps to undo.
func TestStoreFollowToAnotherSpace(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	m := Moved{Moves: vault.Moves{
		{From: "Work/Tasks.db.md", To: "Tasks.db.md"}, {From: "Work/Tasks", To: "Tasks"},
		{From: "Tasks.db.md", To: "Tasks 2.db.md"}, {From: "Tasks", To: "Tasks 2"},
	}}
	for root, files := range map[string][]string{from: {"Work/Tasks/a.md", "Work/Tasks/b.md"}, to: {"Tasks/a.md", "Tasks/b.md", "Tasks 2/a.md"}} {
		for _, rel := range files {
			if err := vault.Write(root, rel, "# "+vault.Title(rel)+"\n"); err != nil {
				t.Fatal(err)
			}
		}
	}
	db := NewDefault("Tasks", SourceConfig{Type: SourceFolder})
	db.Properties = append(db.Properties, Property{ID: "p_other", Key: "other", Name: "Other", Type: PropRelation, Relation: &RelationConfig{TargetDB: "Tasks.db.md"}})
	db.Views[0].ManualOrder = []string{"Work/Tasks/b.md", "Work/Tasks/a.md"}
	db.InlineRows = nil
	s := NewStore(from, "Work/Tasks.db.md", db)
	if _, err := s.Refresh(nil); err != nil {
		t.Fatal(err)
	}
	s.SetRelationResolver(noRelations{})
	for _, ref := range []string{"Tasks/a", "Work/Tasks/b"} {
		if _, err := s.SetCell("Work/Tasks/a.md", "p_other", ListValue(ref)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.SetCell("Work/Tasks/b.md", "p_other", ListValue("Tasks/a", "Work/Tasks/a")); err != nil {
		t.Fatal(err)
	}
	check := func(what, a string) {
		t.Helper()
		got := s.Database()
		if target := got.Properties[len(got.Properties)-1].Relation.TargetDB; target != "Tasks 2.db.md" || got.Title != "Tasks" {
			t.Errorf("%s: %q is related to %q", what, got.Title, target)
		}
		if order := got.Views[0].ManualOrder; !slices.Equal(order, []string{"Tasks/b.md", "Tasks/a.md"}) {
			t.Errorf("%s: the order is %q", what, order)
		}
		for rel, want := range map[string][]string{"Tasks/a.md": {a}, "Tasks/b.md": {"Tasks 2/a", "Tasks/a"}} {
			if rec := s.RecordByPath(rel); rec == nil || rec != s.Record(rel) || !slices.Equal(rec.Props["p_other"].List, want) {
				t.Errorf("%s: %s is %+v", what, rel, rec)
			}
		}
	}
	if !s.Follow(to, m) || s.HasRelationResolver() {
		t.Error("it still is in the space that it left")
	}
	check("moved", "Tasks/b")
	step := func(run func() ([]string, bool)) {
		t.Helper()
		if _, ok := run(); !ok {
			t.Fatal("no step")
		}
	}
	step(s.Undo)
	step(s.Redo)
	check("undone and redone", "Tasks/b")
	step(s.Undo)
	step(s.Undo)
	step(s.Redo)
	step(s.Redo)
	check("undone and redone twice", "Tasks/b")
	if _, err := s.Refresh(nil); err != nil || len(s.Records()) != 2 {
		t.Errorf("there are %d records, %v", len(s.Records()), err)
	}
	if s.Follow(to, m); s.RecordByPath("Tasks 2/a.md") == nil {
		t.Error("a further move does nothing")
	}
}

// After a new column the records are read again. They lead to where they are
// after a move, also after the next look at the files.
func TestStoreFollowAfterRecordsWereReadAgain(t *testing.T) {
	root := t.TempDir()
	if err := vault.Write(root, "Tasks/a.md", "# a\n"); err != nil {
		t.Fatal(err)
	}
	db := NewDefault("Tasks", SourceConfig{Type: SourceFolder})
	db.InlineRows = nil
	s := NewStore(root, "Tasks.db.md", db)
	if _, err := s.Refresh(nil); err != nil {
		t.Fatal(err)
	}
	if err := s.AddProperty(Property{Name: "Note", Type: PropText}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Refresh(nil); err != nil {
		t.Fatal(err)
	}
	m := Moved{Moves: vault.Moves{{From: "Tasks.db.md", To: "Plan.db.md"}, {From: "Tasks", To: "Plan"}}}
	if err := vault.MoveAll(root, m.Moves[1:]); err != nil {
		t.Fatal(err)
	}
	s.Follow(root, m)
	if _, err := s.Refresh(nil); err != nil {
		t.Fatal(err)
	}
	if recs := s.Records(); len(recs) != 1 || recs[0].Path != "Plan/a.md" || recs[0].ID != "Plan/a.md" {
		t.Errorf("the records are %+v", recs)
	}
}

// The rows that a database holds itself follow once as well.
func TestFollowInlineRows(t *testing.T) {
	db := NewDefault("Rows", SourceConfig{Type: SourceInline})
	db.Properties = append(db.Properties, Property{ID: "p_task", Key: "task", Name: "Task", Type: PropRelation, Relation: &RelationConfig{TargetDB: "Work/Tasks.db.md"}})
	db.InlineRows = []*Record{{ID: "r1", Title: "One", Props: map[string]Value{"p_task": ListValue("Work/Tasks/a", "Tasks/a")}}}
	m := Moved{Moves: vault.Moves{{From: "Work/Tasks", To: "Tasks"}, {From: "Tasks", To: "Tasks 2"}}}
	s := NewStore("", "Rows.db.md", db)
	s.Follow("", m)
	db.Follow("Rows.db.md", m)
	for _, rows := range [][]*Record{s.Records(), s.Database().InlineRows, db.InlineRows} {
		if got := rows[0].Props["p_task"].List; !slices.Equal(got, []string{"Tasks/a", "Tasks 2/a"}) {
			t.Errorf("the row has %q", got)
		}
	}
}

// A title from before the file got its name does not come back, one of the
// database's own does.
func TestUndoTitleAfterDatabaseMoved(t *testing.T) {
	s := NewStore("", "Work/Tasks.db.md", NewDefault("Tasks", SourceConfig{Type: SourceFolder}))
	for _, title := range []string{"Team", "Tasks", "Ours"} {
		if err := s.SetTitle(title); err != nil {
			t.Fatal(err)
		}
	}
	s.Follow("", tasksToPlan)
	for i, want := range []string{"Plan", "Team", "Plan"} {
		if _, ok := s.Undo(); !ok || s.Database().Title != want {
			t.Errorf("undone %d: the title is %q", i+1, s.Database().Title)
		}
	}
	for i, want := range []string{"Team", "Plan", "Ours"} {
		if _, ok := s.Redo(); !ok || s.Database().Title != want {
			t.Errorf("redone %d: the title is %q", i+1, s.Database().Title)
		}
	}
}

func TestFollowLinks(t *testing.T) {
	for _, tc := range []struct{ name, text, want string }{
		{"a list", "---\nnext:\n  - \"[[Work/Tasks/a]]\"\n  - \"[[Else/b]]\" # keep\n---\n\n# T\n", "---\nnext:\n  - \"[[Job/Plan/a]]\"\n  - \"[[Else/b]]\" # keep\n---\n\n# T\n"},
		{"a flow list", "---\nnext: [\"[[Work/Tasks/a]]\", '[[Work/Tasks/b|B]]'] # both\n---\n# T\n", "---\nnext: [\"[[Job/Plan/a]]\", '[[Job/Plan/b|B]]'] # both\n---\n# T\n"},
		{"one value", "---\nnext: \"[[Work/Tasks/a.md]]\"\n---\n# T\n", "---\nnext: \"[[Job/Plan/a.md]]\"\n---\n# T\n"},
		{"Windows lines", "---\r\nnext:\r\n  - \"[[Work/Tasks/a]]\"\r\n---\r\n\r\n# T\r\n", "---\r\nnext:\r\n  - \"[[Job/Plan/a]]\"\r\n---\r\n\r\n# T\r\n"},
		{"a title", "---\nnext:\n  - \"[[a]]\"\n---\n# T\n", ""},
		{"a path that is no link", "---\nnext: Work/Tasks/a\n---\n# T\n", ""},
		{"the path of a relation", "---\ntask: Work/Tasks/a # keep\n---\n# T\n", "---\ntask: Job/Plan/a # keep\n---\n# T\n"},
		{"paths of relations", "---\ntask:\n  - Work/Tasks/a.md\n  - Work/Tasks 2/a\n  - a\n---\n# T\n", "---\ntask:\n  - Job/Plan/a.md\n  - Work/Tasks 2/a\n  - a\n---\n# T\n"},
		{"the title of a relation", "---\ngoal: [\"[[Old]]\", old, other]\nnext: \"[[Old]]\"\n---\n# T\n", "---\ngoal: [\"[[New]]\", New, other]\nnext: \"[[Old]]\"\n---\n# T\n"},
		{"another folder", "---\nnext:\n  - \"[[Work/Tasks 2/a]]\"\n---\n# T\n", ""},
		{"the text", "---\ntitle: T\n---\n# T\n\n[[Work/Tasks/a]]\n", ""},
		{"no front matter", "# T\n\n- \"[[Work/Tasks/a]]\"\n", ""},
	} {
		want := tc.want
		if want == "" {
			want = tc.text
		}
		if got := FollowLinks(tc.text, tasksToPlan, map[string]map[string]string{"task": nil, "goal": {"old": "New"}}); got != want {
			t.Errorf("%s:\n%q\nnot\n%q", tc.name, got, want)
		}
	}
	// A title that a link would end early is no link, neither before nor after.
	for _, tc := range []struct{ from, to, text, want string }{
		{"old", "C#", "goal: [\"[[Old]]\", other]\nnext: \"[[Old]]\"", "goal: [\"C#\", other]\nnext: \"[[Old]]\""},
		{"c#", "New", "goal:\n  - \"C#\"\n  - \"[[C|C]]\"\nnext: \"C#\"", "goal:\n  - \"New\"\n  - \"[[C|C]]\"\nnext: \"C#\""},
	} {
		text := FollowLinks("---\n"+tc.text+"\n---\n# T\n", Moved{}, map[string]map[string]string{"goal": {tc.from: tc.to}})
		if want := "---\n" + tc.want + "\n---\n# T\n"; text != want {
			t.Errorf("%s is %s now:\n%q\nnot\n%q", tc.from, tc.to, text, want)
		}
	}
	// Links that can't stand in the entry as it is written are written anew.
	odd := Moved{Moves: vault.Moves{{From: "Work/Tasks", To: `Job "x"`}}}
	text := FollowLinks("---\nother: 1 # keep\nnext:\n  - \"[[Work/Tasks/a]]\"\n---\n# T\n", odd, nil)
	fm, _, _, _ := SplitFrontmatter(text)
	if v, ok := fm.Get("next"); !ok || !slices.Equal(v.List, []string{`[[Job "x"/a]]`}) || !strings.Contains(text, "other: 1 # keep\n") {
		t.Errorf("the front matter is %q", text)
	}
}

// Of two relations with the same title, only the one to the database with the
// renamed record follows, also in what undo brings back.
func TestUndoOfLinksByTitle(t *testing.T) {
	db := NewDefault("Tasks", SourceConfig{Type: SourceInline})
	for _, id := range []string{"rows", "files"} {
		db.Properties = append(db.Properties, Property{ID: id, Key: id, Name: id, Type: PropRelation, Relation: &RelationConfig{TargetDB: id + ".db.md"}})
	}
	db.InlineRows = []*Record{{ID: "r", Title: "One", Props: map[string]Value{"rows": ListValue("Reading"), "files": ListValue("Reading", "other")}}}
	s := NewStore("", "Tasks.db.md", db)
	if _, err := s.SetCell("r", "files", ListValue("other")); err != nil {
		t.Fatal(err)
	}
	s.Follow("", Moved{Moves: vault.Moves{{From: "files/Reading.md", To: "files/Books.md"}}, Records: map[string]map[string]string{"files.db.md": {"reading": "Books"}}})
	s.Undo()
	props := s.Record("r").Props
	if got := [][]string{props["rows"].List, props["files"].List}; !slices.Equal(got[0], []string{"Reading"}) || !slices.Equal(got[1], []string{"Books", "other"}) {
		t.Errorf("the row links to %q", got)
	}
}

func TestRetitled(t *testing.T) {
	moves := vault.Moves{{From: "Goals/A.md", To: "Goals/B.md"}, {From: "Goals/sub/C.md", To: "Goals/sub/D.md"}, {From: "Else/E.md", To: "Else/F.md"}, {From: "Goals/G.md", To: "Else/G.md"}}
	documents := []string{"Goals/B.md", "Goals/sub/D.md", "Goals/sub/a.md", "Else/F.md", "Else/G.md", "Else/c.md"}
	for name, tc := range map[string]struct {
		source SourceConfig
		want   map[string]string
	}{
		"folder":            {SourceConfig{Type: SourceFolder}, map[string]string{"a": "B"}},
		"folder and deeper": {SourceConfig{Type: SourceFolder, Recursive: true}, map[string]string{"c": "D"}},
		"space":             {SourceConfig{Type: SourceSpace}, map[string]string{"e": "F"}},
		"rows":              {SourceConfig{Type: SourceInline}, nil},
	} {
		if got := NewStore("", "Goals.db.md", NewDefault("Goals", tc.source)).Retitled(moves, documents); !maps.Equal(got, tc.want) {
			t.Errorf("%s: %q, not %q", name, got, tc.want)
		}
	}
}

func TestMovedRefs(t *testing.T) {
	rows := func(names ...string) (out []rowTitle) {
		for _, name := range names {
			title, id, _ := strings.Cut(name, "=")
			out = append(out, rowTitle{id, title})
		}
		return out
	}
	for name, tc := range map[string]struct {
		was, now []rowTitle
		links    map[string]string
	}{
		"another title":         {rows("A=1", "B=2"), rows("C=1", "B=2"), map[string]string{"A": "C", "a": "C", "[[A]]": "[[C]]", "B": "B", "1": "1"}},
		"the same":              {rows("A=1", "B=2"), rows("A=1", "B=2"), map[string]string{"A": "A"}},
		"two change places":     {rows("A=1", "B=2"), rows("B=1", "A=2"), map[string]string{"A": "B", "B": "A"}},
		"title of a later row":  {rows("A=1", "B=2"), rows("B=1", "B=2"), map[string]string{"A": "B", "B": "2", "b": "2"}},
		"title of a former row": {rows("A=1", "B=2"), rows("A=1", "A=2"), map[string]string{"A": "A", "B": "2"}},
		"one title no more":     {rows("A=1", "A=2"), rows("A=1", "B=2"), map[string]string{"A": "A", "2": "B"}},
		"first of one title":    {rows("A=1", "A=2"), rows("B=1", "A=2"), map[string]string{"A": "B", "2": "A"}},
		"other case":            {rows("a=1", "A=2"), rows("a=1", "B=2"), map[string]string{"a": "a", "A": "B", "2": "B"}},
		"case changed":          {rows("a=1"), rows("A=1"), map[string]string{"a": "A"}},
		"no title yet":          {rows("=1"), rows("A=1"), map[string]string{"1": "A"}},
		"signs":                 {rows("A/b#1|c=1"), rows("D=1"), map[string]string{"A/b#1|c": "D", "[[A/b#1|c]]": "[[D]]", "A": "A"}},
		"gone":                  {rows("A=1"), nil, map[string]string{"A": "A"}},
		"first gone":            {rows("A=1", "A=2"), rows("A=2"), map[string]string{"A": "1", "2": "A"}},
		"first back":            {rows("A=2"), rows("A=1", "A=2"), map[string]string{"A": "2", "1": "A"}},
		"new":                   {rows("A=1"), rows("A=1", "A=2"), map[string]string{"A": "A", "2": "2"}},
	} {
		refs := movedRefs(tc.was, tc.now)
		changed := false
		for ref, want := range tc.links {
			changed = changed || ref != want
			if got := (Moved{}).link(ref, refs); got != want {
				t.Errorf("%s: %q leads to %q, not %q", name, ref, got, want)
			}
		}
		if (refs != nil) != changed {
			t.Errorf("%s: %q", name, refs)
		}
	}
}

// Rows that link to each other still do after one of them got another title,
// also in one edit with the links, and when that is undone and done again.
func TestLinksToARenamedRow(t *testing.T) {
	s := rowsStore("Rows.db.md", []Property{linked("next", "", "prev"), linked("prev", "Rows.db.md", "next"), linked("else", "Else.db.md", "")}, "a", "b", "c")
	title := s.Database().TitleProperty().ID
	for _, ed := range []CellEdit{{"id-a", "next", ListValue("b")}, {"id-c", "else", ListValue("b")}} {
		if _, err := s.SetCell(ed.RecordID, ed.PropID, ed.Value); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.UpdateView(func() ViewConfig {
		v := s.Database().Views[0]
		v.Filter = &FilterGroup{Rules: []FilterRule{{PropertyID: "next", Op: OpContains, Value: ListValue("b")}}}
		return v
	}()); err != nil {
		t.Fatal(err)
	}
	check := func(when, b string, next, prev [][]string) {
		t.Helper()
		wantLinks(t, when, s, "next", next...)
		wantLinks(t, when, s, "prev", prev...)
		wantLinks(t, when, s, "else", nil, nil, []string{"b"})
		if got := s.Database().Views[0].Filter.Rules[0].Value.List; !slices.Equal(got, []string{b}) {
			t.Errorf("%s: the filter has %q", when, got)
		}
	}
	before := func(when string) { check(when, "b", [][]string{{"b"}, nil, nil}, [][]string{nil, {"a"}, nil}) }
	after := func(when string) { check(when, "B 2", [][]string{{"B 2"}, nil, nil}, [][]string{nil, {"a"}, nil}) }
	before("linked")
	if _, err := s.SetCell("id-b", title, TextValue("B 2")); err != nil {
		t.Fatal(err)
	}
	after("renamed")
	s.Undo()
	before("undone")
	s.Redo()
	after("done again")
	s.Undo()

	// The edit has the links as they are before it.
	if _, err := s.SetCellsBatch([]CellEdit{{"id-b", title, TextValue("d")}, {"id-c", "next", ListValue("b", "a")}}); err != nil {
		t.Fatal(err)
	}
	check("both", "d", [][]string{{"d"}, nil, {"d", "a"}}, [][]string{{"c"}, {"a", "c"}, nil})
	s.Undo()
	before("both undone")
	s.Redo()
	check("both done again", "d", [][]string{{"d"}, nil, {"d", "a"}}, [][]string{{"c"}, {"a", "c"}, nil})
}

// Links to one of several rows with the same title lead to that one, whatever
// happens to the others.
func TestLinksToRowsOfOneTitle(t *testing.T) {
	s := rowsStore("Rows.db.md", []Property{linked("next", "", "prev"), linked("prev", "", "next"), linked("one", "", "")}, "a", "b", "c")
	title := s.Database().TitleProperty().ID
	if _, err := s.SetCellsBatch([]CellEdit{{"id-a", title, TextValue("x")}, {"id-b", title, TextValue("x")}}); err != nil {
		t.Fatal(err)
	}
	var refs []string
	for _, c := range s.RelationCandidates(linked("next", "", "prev")) {
		refs = append(refs, c.Ref)
	}
	if !slices.Equal(refs, []string{"x", "id-b", "c"}) {
		t.Errorf("to pick from are %q", refs)
	}
	for _, ed := range []CellEdit{{"id-b", "next", ListValue("c")}, {"id-c", "next", ListValue("x")}, {"id-c", "one", ListValue("x", "id-b")}} {
		if _, err := s.SetCell(ed.RecordID, ed.PropID, ed.Value); err != nil {
			t.Fatal(err)
		}
	}
	linked := func(when string) {
		t.Helper()
		wantLinks(t, when, s, "next", nil, []string{"c"}, []string{"x"})
		wantLinks(t, when, s, "prev", []string{"c"}, nil, []string{"id-b"})
		wantLinks(t, when, s, "one", nil, nil, []string{"x", "id-b"})
	}
	linked("linked")
	if _, err := s.DeleteRecord("id-a"); err != nil {
		t.Fatal(err)
	}
	wantLinks(t, "first deleted", s, "next", []string{"c"}, nil)
	wantLinks(t, "first deleted", s, "prev", nil, []string{"x"})
	wantLinks(t, "first deleted", s, "one", nil, []string{"id-a", "x"})
	s.Undo()
	linked("undone")
	if _, err := s.SetCell("id-a", title, TextValue("y")); err != nil {
		t.Fatal(err)
	}
	wantLinks(t, "first renamed", s, "next", nil, []string{"c"}, []string{"y"})
	wantLinks(t, "first renamed", s, "prev", []string{"c"}, nil, []string{"x"})
	wantLinks(t, "first renamed", s, "one", nil, nil, []string{"y", "x"})
	s.Undo()
	linked("undone")
	if _, err := s.SetCell("id-b", "next", EmptyValue()); err != nil {
		t.Fatal(err)
	}
	wantLinks(t, "second unlinked", s, "prev", []string{"c"}, nil, nil)
}

// The file of a record can have another name than the record, as that of a new
// one does once it gets a title.
func TestTitleOfALinkedFile(t *testing.T) {
	root, prop := t.TempDir(), linked("release", "Releases.db.md", "")
	raw, err := EncodeDatabaseMarkdown(NewDefault("Releases", SourceConfig{Type: SourceFolder}), nil)
	if err != nil {
		t.Fatal(err)
	}
	for rel, text := range map[string]string{"Releases.db.md": raw, "Releases/New.md": "# 1.0\n"} {
		if err := vault.Write(root, rel, text); err != nil {
			t.Fatal(err)
		}
	}
	tasks := NewStore(root, "Tasks.db.md", NewDefault("Tasks", SourceConfig{Type: SourceInline}))
	for ref, want := range map[string]string{"Releases/New": "1.0", "Releases/Gone": ""} {
		if got := tasks.LinkTitle(prop, ref); got != want {
			t.Errorf("the title of %q is %q, want %q", ref, got, want)
		}
	}
}
