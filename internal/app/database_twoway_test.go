package app

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/uitest"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/egoist/mygo/ui"
)

func relationDatabase(title string, source database.SourceConfig, target string) *database.Database {
	db := database.NewDefault(title, source)
	if target != "" {
		db.Properties = append(db.Properties, database.Property{ID: "p_rel", Key: "goals", Name: "Goals", Type: database.PropRelation, Relation: &database.RelationConfig{TargetDB: target}})
	}
	return db
}

// enableTwoWay clicks the button of the column Goals of the database shown.
func enableTwoWay(t *testing.T, tt *ui.Tester) {
	t.Helper()
	for _, name := range []string{"属性", "配置属性: Goals", "启用双向关联"} {
		b, ok := tt.AccessByRole(ui.RoleButton, name)
		if !ok {
			t.Fatalf("no button %q", name)
		}
		tt.ClickAt(ui.Point{X: b.Bounds.X + b.Bounds.W/2, Y: b.Bounds.Y + b.Bounds.H/2})
		tt.Frame()
	}
	settle(tt)
}

// The links that were there before a relation goes both ways go both ways too.
func TestTwoWayRelationHasTheLinksFromBefore(t *testing.T) {
	folder, inline := database.SourceConfig{Type: database.SourceFolder}, database.SourceConfig{Type: database.SourceInline}
	for name, tc := range map[string]struct {
		goals database.SourceConfig
		open  bool
	}{
		"closed":     {folder, false},
		"open":       {folder, true},
		"rows":       {inline, false},
		"rows, open": {inline, true},
	} {
		t.Run(name, func(t *testing.T) {
			a, tt := newTestApp(t)
			tt.Resize(2400, 900)
			sp := a.state.ActiveSpace()
			files := map[string]string{
				"Tasks.db.md": encodedDatabase(t, "", relationDatabase("Tasks", folder, "Goals.db.md")),
				"Tasks/a.md":  "---\ngoals:\n  - \"[[Goals/g]]\"\n---\n\n# A\n",
				"Tasks/b.md":  "---\ngoals:\n  - \"[[Goals/g]]\"\n  - \"[[Goals/h]]\"\n---\n\n# B\n",
				"Tasks/c.md":  "# C\n",
				"Goals/g.md":  "# G\n\nText.\n",
				"Goals/h.md":  "# H\n",
			}
			goals := relationDatabase("Goals", tc.goals, "")
			if tc.goals.Type == database.SourceInline {
				delete(files, "Goals/g.md")
				delete(files, "Goals/h.md")
				files["Tasks/a.md"] = strings.ReplaceAll(files["Tasks/a.md"], "Goals/", "")
				files["Tasks/b.md"] = strings.ReplaceAll(files["Tasks/b.md"], "Goals/", "")
				goals.InlineRows = []*database.Record{{ID: "r1", Title: "g"}, {ID: "r2", Title: "h"}}
			}
			files["Goals.db.md"] = encodedDatabase(t, "", goals)
			writeSpaceFiles(t, sp, files)
			a.refreshTree()
			a.open("Tasks.db.md")
			settle(tt)
			db := a.doc
			if tc.open {
				a.openSplit(sp, "Goals.db.md", false, false)
				settle(tt)
				a.activateDocument(db)
				settle(tt)
			}
			enableTwoWay(t, tt)
			if !a.flush() {
				t.Fatalf("not saved: %v", a.notices)
			}
			st, err := database.Open(sp.Root, "Goals.db.md", nil)
			if err != nil {
				t.Fatal(err)
			}
			prop, _ := db.dbView.Store.Database().PropertyByID("p_rel")
			got := map[string]string{}
			for _, rec := range st.Records() {
				got[strings.ToLower(rec.Title)] = strings.Join(rec.Props[prop.Relation.SyncedPropID].List, " ")
			}
			if got["g"] != "Tasks/a Tasks/b" || got["h"] != "Tasks/b" {
				t.Errorf("the goals link back to %q", got)
			}
			if tc.open {
				if d := a.residentDocument(sp.ID, "Goals.db.md"); d == nil || d.conflict {
					t.Errorf("the open database has a conflict")
				}
			}
			if tc.goals.Type == database.SourceFolder && !strings.Contains(spaceFiles(t, sp)["Goals/g.md"], "# G\n\nText.") {
				t.Error("the text of a goal is gone")
			}

			// Once more changes nothing.
			before := spaceFiles(t, sp)
			affected, err := db.dbView.Store.FillSyncedRelation("p_rel")
			if err != nil || len(affected) > 0 {
				t.Fatalf("changed %q, %v", affected, err)
			}
			settle(tt)
			for rel, text := range spaceFiles(t, sp) {
				if text != before[rel] {
					t.Errorf("%s changed again", rel)
				}
			}
		})
	}
}

func TestTwoWayRelationWithItself(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Resize(2400, 900)
	sp := a.state.ActiveSpace()
	db := relationDatabase("Tasks", database.SourceConfig{Type: database.SourceFolder}, "Tasks.db.md")
	writeSpaceFiles(t, sp, map[string]string{
		"Tasks.db.md": encodedDatabase(t, "", db),
		"Tasks/a.md":  "---\ngoals:\n  - \"[[Tasks/b]]\"\n---\n\n# A\n",
		"Tasks/b.md":  "# B\n",
	})
	a.refreshTree()
	a.open("Tasks.db.md")
	settle(tt)
	enableTwoWay(t, tt)
	if !a.flush() {
		t.Fatalf("not saved: %v", a.notices)
	}
	if text := spaceFiles(t, sp)["Tasks/b.md"]; !strings.Contains(text, "[[Tasks/a]]") {
		t.Errorf("the other record is\n%s", text)
	}
}

// A locked database gets no column, and the user is told why.
func TestTwoWayRelationWithALockedDatabase(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Resize(2400, 900)
	sp := a.state.ActiveSpace()
	folder := database.SourceConfig{Type: database.SourceFolder}
	writeSpaceFiles(t, sp, map[string]string{
		"Tasks.db.md": encodedDatabase(t, "", relationDatabase("Tasks", folder, "Goals.db.md")),
		"Goals.db.md": encodedDatabase(t, "", relationDatabase("Goals", folder, "")),
		"Tasks/a.md":  "---\ngoals:\n  - \"[[Goals/g]]\"\n---\n\n# A\n",
		"Goals/g.md":  "# G\n",
	})
	sp.SetReadOnly("Goals.db.md", true)
	a.refreshTree()
	a.open("Tasks.db.md")
	settle(tt)
	before := spaceFiles(t, sp)
	enableTwoWay(t, tt)
	if !a.flush() {
		t.Fatalf("not saved: %v", a.notices)
	}
	for rel, text := range spaceFiles(t, sp) {
		if text != before[rel] {
			t.Errorf("%s changed:\n%s", rel, text)
		}
	}
	if !tt.HasText("「Goals」已锁定，解锁后才能修改。") {
		t.Errorf("nothing is said, texts %q", tt.Texts())
	}
	if tt.HasText("已同步") {
		t.Error("the relation is shown as one that goes both ways")
	}
}

// twoWay are databases of tasks and goals with a relation that goes both ways,
// which is the second column of either.
func twoWay() (tasks, goals *database.Database) {
	folder := database.SourceConfig{Type: database.SourceFolder}
	tasks, goals = relationDatabase("Tasks", folder, "Goals.db.md"), relationDatabase("Goals", folder, "Tasks.db.md")
	tasks.Properties[len(tasks.Properties)-1].Relation.SyncedPropID = "p_back"
	back := &goals.Properties[len(goals.Properties)-1]
	back.ID, back.Key, back.Name, back.Relation.SyncedPropID = "p_back", "back", "Back", "p_rel"
	return tasks, goals
}

func databaseEmbed(rel string) string {
	return "\n" + editor.FormatDatabaseEmbed(editor.DatabaseEmbedSpec{Target: rel, ViewID: "view_table", Height: 300}, "| 名称 |\n| --- |\n| x |\n") + "\n"
}

// pickGoal links the task a to ref in the view of the tasks on the screen.
func pickGoal(t *testing.T, a *App, tt *ui.Tester, ref string) {
	t.Helper()
	st, opts, _, err := a.loadDatabaseFor(a.doc, "Tasks.db.md")
	if err != nil {
		t.Fatal(err)
	}
	affected, err := st.SetCell("Tasks/a.md", "p_rel", database.ListValue(ref))
	if err != nil {
		t.Fatal(err)
	}
	opts.OnChanged(affected)
	settle(tt)
	if !a.flush() {
		t.Fatalf("not saved: %v", a.notices)
	}
}

// Undo in the other database takes the links back out of it, not those out of
// the records that had them before the relation went both ways.
func TestTwoWayRelationUndoneInTheOtherDatabase(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Resize(2400, 900)
	sp := a.state.ActiveSpace()
	folder := database.SourceConfig{Type: database.SourceFolder}
	writeSpaceFiles(t, sp, map[string]string{
		"Tasks.db.md": encodedDatabase(t, "", relationDatabase("Tasks", folder, "Goals.db.md")),
		"Goals.db.md": encodedDatabase(t, "", relationDatabase("Goals", folder, "")),
		"Tasks/a.md":  "---\ngoals:\n  - \"[[Goals/g]]\"\n---\n\n# A\n",
		"Goals/g.md":  "# G\n",
	})
	a.refreshTree()
	a.open("Tasks.db.md")
	settle(tt)
	db := a.doc
	a.openSplit(sp, "Goals.db.md", false, false)
	settle(tt)
	a.activateDocument(db)
	settle(tt)
	enableTwoWay(t, tt)
	goals := a.residentDocument(sp.ID, "Goals.db.md")
	a.activateDocument(goals)
	settle(tt)
	goals.dbView.Focus()
	tt.Frame()
	for i, mods := range []ui.Modifiers{ui.Cmd, ui.Cmd | ui.Shift} {
		tt.Key(mods, ui.KeyZ)
		settle(tt)
		if !a.flush() {
			t.Fatalf("not saved: %v", a.notices)
		}
		files := spaceFiles(t, sp)
		if !strings.Contains(files["Tasks/a.md"], "[[Goals/g]]") {
			t.Errorf("step %d: the task lost its link:\n%s", i, files["Tasks/a.md"])
		}
		if strings.Contains(files["Goals/g.md"], "[[Tasks/a]]") != (i == 1) {
			t.Errorf("step %d: the goal is\n%s", i, files["Goals/g.md"])
		}
	}
}

// Without its column in the other database, a relation still takes what the
// user picks on a page.
func TestTwoWayRelationWithoutTheOtherColumn(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Resize(1600, 1400)
	sp := a.state.ActiveSpace()
	tasks, goals := twoWay()
	goals.Properties = goals.Properties[:len(goals.Properties)-1]
	writeSpaceFiles(t, sp, map[string]string{
		"Tasks.db.md": encodedDatabase(t, "", tasks),
		"Goals.db.md": encodedDatabase(t, "", goals),
		"Tasks/a.md":  "# A\n",
		"Goals/g.md":  "# G\n",
		"Page.md":     "# Page\n" + databaseEmbed("Tasks.db.md") + databaseEmbed("Goals.db.md"),
	})
	a.refreshTree()
	a.open("Page.md")
	settle(tt)
	if _, _, _, err := a.loadDatabaseFor(a.doc, "Goals.db.md"); err != nil {
		t.Fatal(err)
	}
	pickGoal(t, a, tt, "Goals/g")
	if text := spaceFiles(t, sp)["Tasks/a.md"]; !strings.Contains(text, "[[Goals/g]]") {
		t.Errorf("the pick is gone, the file is\n%s", text)
	}
}

// Rows of a database on a page get the link back in the file, too.
func TestTwoWayRelationWithRowsOnAPage(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Resize(1600, 1400)
	sp := a.state.ActiveSpace()
	tasks, goals := twoWay()
	goals.Source.Type = database.SourceInline
	goals.InlineRows = []*database.Record{{ID: "r1", Title: "g"}}
	writeSpaceFiles(t, sp, map[string]string{
		"Tasks.db.md": encodedDatabase(t, "", tasks),
		"Goals.db.md": encodedDatabase(t, "", goals),
		"Tasks/a.md":  "# A\n",
		"Page.md":     "# Page\n" + databaseEmbed("Tasks.db.md") + databaseEmbed("Goals.db.md"),
	})
	a.refreshTree()
	a.open("Page.md")
	settle(tt)
	if _, _, _, err := a.loadDatabaseFor(a.doc, "Goals.db.md"); err != nil {
		t.Fatal(err)
	}
	pickGoal(t, a, tt, "g")
	if text := spaceFiles(t, sp)["Goals.db.md"]; !strings.Contains(text, "Tasks/a") {
		t.Errorf("the row does not link back:\n%s", text)
	}
}

// The link back goes to the record that was picked, not to one in another
// folder with the same name.
func TestTwoWayRelationOfOneNameInTwoFolders(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Resize(2400, 900)
	sp := a.state.ActiveSpace()
	tasks, goals := twoWay()
	goals.Source.Recursive = true
	writeSpaceFiles(t, sp, map[string]string{
		"Tasks.db.md":        encodedDatabase(t, "", tasks),
		"Goals.db.md":        encodedDatabase(t, "", goals),
		"Tasks/a.md":         "# A\n",
		"Goals/2026/plan.md": "# Plan\n",
		"Goals/2027/plan.md": "# Plan\n",
	})
	a.refreshTree()
	a.open("Tasks.db.md")
	settle(tt)
	pickGoal(t, a, tt, "Goals/2027/plan")
	files := spaceFiles(t, sp)
	if strings.Contains(files["Goals/2026/plan.md"], "Tasks/a") || !strings.Contains(files["Goals/2027/plan.md"], "Tasks/a") {
		t.Errorf("2026: %q\n2027: %q", files["Goals/2026/plan.md"], files["Goals/2027/plan.md"])
	}
}

// twoWaySpace has the databases of twoWay, which change may change before they
// are written, with the tasks a and b and the goals g and h. The task a has the
// goal g. More are other files, or others in the place of these.
func twoWaySpace(t *testing.T, change func(tasks, goals *database.Database), more map[string]string) (*App, *ui.Tester) {
	t.Helper()
	a, tt := newTestApp(t)
	tt.Resize(2400, 900)
	tasks, goals := twoWay()
	if change != nil {
		change(tasks, goals)
	}
	files := map[string]string{
		"Tasks.db.md": encodedDatabase(t, "", tasks),
		"Goals.db.md": encodedDatabase(t, "", goals),
		"Tasks/a.md":  "---\ngoals:\n  - \"[[Goals/g]]\"\n---\n\n# A\n",
		"Tasks/b.md":  "# B\n",
		"Goals/g.md":  "---\nback:\n  - \"[[Tasks/a]]\"\n---\n\n# G\n",
		"Goals/h.md":  "# H\n",
	}
	for rel, text := range more {
		files[rel] = text
	}
	writeSpaceFiles(t, a.state.ActiveSpace(), files)
	a.refreshTree()
	return a, tt
}

// openAt opens the document rel.
func openAt(t *testing.T, a *App, tt *ui.Tester, rel string) {
	t.Helper()
	a.open(rel)
	settle(tt)
	if a.doc == nil || a.doc.rel != rel || a.doc.loadErr != nil {
		t.Fatalf("%s is not open: %q", rel, a.notices)
	}
}

// changed does what the view of the database shown does after a change of the
// records, and saves.
func changed(t *testing.T, a *App, tt *ui.Tester, affected []string, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	a.databaseOptionsFor(a.doc).OnChanged(affected)
	settle(tt)
	if !a.flush() {
		t.Fatalf("not saved: %q", a.notices)
	}
}

// relate has the record of the database shown link to refs in the column prop.
func relate(t *testing.T, a *App, tt *ui.Tester, record, prop string, refs ...string) {
	t.Helper()
	affected, err := a.doc.dbView.Store.SetCell(record, prop, database.ListValue(refs...))
	changed(t, a, tt, affected, err)
}

// linksIn are the links of the records of the database rel in the column prop,
// by the names of the records, as they are on the disk.
func linksIn(t *testing.T, a *App, rel, prop string) map[string]string {
	t.Helper()
	st, err := database.Open(a.state.ActiveSpace().Root, rel, nil)
	if err != nil {
		t.Fatal(err)
	}
	links := map[string]string{}
	for _, rec := range st.Records() {
		links[strings.ToLower(rec.Title)] = strings.Join(rec.Props[prop].List, " ")
	}
	return links
}

// A copy of a database has its own records. What they link to does not change
// the databases that the original is related to, unless the relation of the
// copy is made one that goes both ways, which leaves that of the original.
func TestCopyOfADatabaseWithATwoWayRelation(t *testing.T) {
	a, tt := twoWaySpace(t, nil, nil)
	sp := a.state.ActiveSpace()
	a.copied = []place{{sp.ID, "Tasks.db.md"}, {sp.ID, "Tasks"}}
	a.pasteInto(sp, "", "")
	settle(tt)
	before := spaceFiles(t, sp)
	openAt(t, a, tt, "Tasks 2.db.md")
	relate(t, a, tt, "Tasks 2/b.md", "p_rel", "Goals/h")
	files := spaceFiles(t, sp)
	if !strings.Contains(files["Tasks 2/b.md"], "[[Goals/h]]") {
		t.Errorf("the copy has\n%s", files["Tasks 2/b.md"])
	}
	for _, rel := range []string{"Goals/h.md", "Goals.db.md"} {
		if files[rel] != before[rel] {
			t.Errorf("%s changed:\n%s", rel, files[rel])
		}
	}

	for _, name := range []string{"属性", "配置属性: Goals"} {
		b, _ := tt.AccessByRole(ui.RoleButton, name)
		tt.ClickAt(ui.Point{X: b.Bounds.X + b.Bounds.W/2, Y: b.Bounds.Y + b.Bounds.H/2})
		tt.Frame()
	}
	if !tt.HasText("双向关联") || tt.HasText("已同步") {
		t.Errorf("the relation of the copy is shown as one that goes both ways: %q", tt.Texts())
	}
	if _, err := a.doc.dbView.Store.SetupTwoWayRelation("p_rel", "Goals.db.md", "Copies"); err != nil {
		t.Fatal(err)
	}
	links, err := a.doc.dbView.Store.FillSyncedRelation("p_rel")
	changed(t, a, tt, links, err)
	prop, _ := a.doc.dbView.Store.Database().PropertyByID("p_rel")
	if got := linksIn(t, a, "Goals.db.md", prop.Relation.SyncedPropID); got["g"] != "Tasks 2/a" || got["h"] != "Tasks 2/b" {
		t.Errorf("the goals link to the copy as %q", got)
	}
	openAt(t, a, tt, "Tasks.db.md")
	relate(t, a, tt, "Tasks/b.md", "p_rel", "Goals/h")
	if got := linksIn(t, a, "Goals.db.md", "p_back"); got["g"] != "Tasks/a" || got["h"] != "Tasks/b" {
		t.Errorf("the goals link to the original as %q", got)
	}
}

// After one side of a two-way relation was given another target, the other one
// writes nothing into it. It is the other side again when the relation is back.
func TestTwoWayRelationWithAnotherTarget(t *testing.T) {
	a, tt := twoWaySpace(t, nil, map[string]string{
		"Teams.db.md": encodedDatabase(t, "", database.NewDefault("Teams", database.SourceConfig{Type: database.SourceFolder})),
		"Teams/x.md":  "# X\n",
	})
	openAt(t, a, tt, "Tasks.db.md")
	for _, name := range []string{"属性", "配置属性: Goals"} {
		b, ok := tt.AccessByRole(ui.RoleButton, name)
		if !ok {
			t.Fatalf("no button %q", name)
		}
		tt.ClickAt(ui.Point{X: b.Bounds.X + b.Bounds.W/2, Y: b.Bounds.Y + b.Bounds.H/2})
		tt.Frame()
	}
	if !tt.HasText("已同步") {
		t.Error("the relation is not shown as one that goes both ways")
	}
	b, ok := tt.AccessByRole(ui.RoleMenuButton, "Goals")
	if !ok {
		t.Fatal("no menu of databases")
	}
	tt.ClickAt(ui.Point{X: b.Bounds.X + b.Bounds.W/2, Y: b.Bounds.Y + b.Bounds.H/2})
	tt.Frame()
	if err := uitest.ChooseMenuItem(tt, "Teams"); err != nil {
		t.Fatal(err)
	}
	settle(tt)
	if !a.flush() {
		t.Fatal(a.notices)
	}
	openAt(t, a, tt, "Goals.db.md")
	relate(t, a, tt, "Goals/h.md", "p_back", "Tasks/b")
	if got := linksIn(t, a, "Tasks.db.md", "p_rel"); got["b"] != "" {
		t.Errorf("a column of teams has the goal %q", got["b"])
	}

	openAt(t, a, tt, "Tasks.db.md")
	st := a.doc.dbView.Store
	prop, _ := st.Database().PropertyByID("p_rel")
	prop.Relation.TargetDB = "Goals.db.md"
	paths, err := st.UpdateProperty(*prop)
	changed(t, a, tt, paths, err)
	if _, err := st.SetupTwoWayRelation("p_rel", "Goals.db.md", ""); err != nil {
		t.Fatal(err)
	}
	changed(t, a, tt, nil, nil)
	if goals := readDatabase(t, a.state.ActiveSpace(), "Goals.db.md"); len(goals.Properties) != len(readDatabase(t, a.state.ActiveSpace(), "Tasks.db.md").Properties) {
		t.Errorf("the goals have another column: %+v", goals.Properties)
	}
	openAt(t, a, tt, "Goals.db.md")
	relate(t, a, tt, "Goals/h.md", "p_back", "Tasks/a", "Tasks/b")
	if got := linksIn(t, a, "Tasks.db.md", "p_rel"); got["a"] != "Goals/g Goals/h" {
		t.Errorf("the task has the goals %q", got["a"])
	}
}

// Enabling it once more after that was undone finds the column of the first
// time.
func TestTwoWayRelationEnabledAgain(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Resize(2400, 900)
	folder := database.SourceConfig{Type: database.SourceFolder}
	sp := a.state.ActiveSpace()
	goals := relationDatabase("Goals", folder, "")
	writeSpaceFiles(t, sp, map[string]string{
		"Tasks.db.md": encodedDatabase(t, "", relationDatabase("Tasks", folder, "Goals.db.md")),
		"Goals.db.md": encodedDatabase(t, "", goals),
		"Tasks/a.md":  "---\ngoals:\n  - \"[[Goals/g]]\"\n---\n\n# A\n",
		"Goals/g.md":  "# G\n",
	})
	a.refreshTree()
	openAt(t, a, tt, "Tasks.db.md")
	st := a.doc.dbView.Store
	for range 2 {
		if _, err := st.SetupTwoWayRelation("p_rel", "Goals.db.md", ""); err != nil {
			t.Fatal(err)
		}
		if got := readDatabase(t, sp, "Goals.db.md").Properties; len(got) != len(goals.Properties)+1 {
			t.Errorf("the goals have the columns %+v", got)
		}
		st.Undo()
	}
}

// undo and redo do so in the database shown, as its view does.
func undo(t *testing.T, a *App, tt *ui.Tester) {
	t.Helper()
	paths, ok := a.doc.dbView.Store.Undo()
	if !ok {
		t.Fatal("nothing to undo")
	}
	changed(t, a, tt, paths, nil)
}

func redo(t *testing.T, a *App, tt *ui.Tester) {
	t.Helper()
	paths, ok := a.doc.dbView.Store.Redo()
	if !ok {
		t.Fatal("nothing to redo")
	}
	changed(t, a, tt, paths, nil)
}

// A task has one goal at most. Picking it in another goal takes it from the
// goal that had it, in one step for undo, and leaves it there when the task is
// locked and keeps its goal.
func TestTwoWayRelationWithOneLinkOnTheOtherSide(t *testing.T) {
	oneGoal := func(tasks, _ *database.Database) {
		tasks.Properties[len(tasks.Properties)-1].Relation.LimitOne = true
	}
	rows := func(tasks, goals *database.Database) {
		oneGoal(tasks, goals)
		tasks.Source.Type = database.SourceInline
		tasks.InlineRows = []*database.Record{{ID: "r1", Title: "A", Props: map[string]database.Value{"p_rel": database.ListValue("Goals/g")}}, {ID: "r2", Title: "B"}}
	}
	for name, tc := range map[string]struct {
		change       func(tasks, goals *database.Database)
		task         string
		open, locked bool
	}{
		"closed": {oneGoal, "Tasks/a", false, false},
		"open":   {oneGoal, "Tasks/a", true, false},
		"rows":   {rows, "A", false, false},
		"locked": {oneGoal, "Tasks/a", false, true},
	} {
		t.Run(name, func(t *testing.T) {
			a, tt := twoWaySpace(t, tc.change, map[string]string{"Goals/g.md": "---\nback:\n  - \"[[" + tc.task + "]]\"\n---\n\n# G\n"})
			sp := a.state.ActiveSpace()
			if tc.locked {
				sp.SetReadOnly("Tasks/a.md", true)
			}
			openAt(t, a, tt, "Goals.db.md")
			if tc.open {
				goals := a.doc
				a.openSplit(sp, "Tasks.db.md", false, false)
				settle(tt)
				a.activateDocument(goals)
				settle(tt)
			}
			check := func(when, goal, g, h string) {
				t.Helper()
				if got := linksIn(t, a, "Tasks.db.md", "p_rel"); got["a"] != goal {
					t.Errorf("%s: the task has the goal %q, not %q", when, got["a"], goal)
				}
				if got := linksIn(t, a, "Goals.db.md", "p_back"); got["g"] != g || got["h"] != h {
					t.Errorf("%s: the goals have %q", when, got)
				}
			}
			relate(t, a, tt, "Goals/h.md", "p_back", tc.task)
			if tc.locked {
				check("locked", "Goals/g", tc.task, tc.task)
				return
			}
			check("picked", "Goals/h", "", tc.task)
			undo(t, a, tt)
			check("undone", "Goals/g", tc.task, "")
			redo(t, a, tt)
			check("done again", "Goals/h", "", tc.task)
		})
	}
}

// rowsOf keeps the records of twoWaySpace in the file of the tasks.
func rowsOf(tasks *database.Database) string {
	tasks.Source.Type = database.SourceInline
	tasks.InlineRows = []*database.Record{{ID: "r1", Title: "A", Props: map[string]database.Value{"p_rel": database.ListValue("Goals/g")}}, {ID: "r2", Title: "B"}}
	return "---\nback:\n  - \"[[A]]\"\n---\n\n# G\n"
}

// create adds a record to the database shown, as its view does.
func create(t *testing.T, a *App, tt *ui.Tester, title string, props map[string]database.Value) *database.Record {
	t.Helper()
	rec, err := a.doc.dbView.Store.CreateRecord(title, props, "")
	if err != nil {
		t.Fatal(err)
	}
	a.databaseOptionsFor(a.doc).OnAfterCreate(rec)
	var affected []string
	if rec.Path != "" {
		affected = []string{rec.Path}
	}
	changed(t, a, tt, affected, nil)
	return rec
}

// remove deletes a record of the database shown, as its view does. It returns
// what the user can do to restore a file.
func remove(t *testing.T, a *App, tt *ui.Tester, id string) (restore func()) {
	t.Helper()
	path, err := a.doc.dbView.Store.DeleteRecord(id)
	if err != nil {
		t.Fatal(err)
	}
	if undos := len(a.undos); path != "" {
		if a.databaseOptionsFor(a.doc).OnTrashRecords([]string{path}); len(a.undos) > undos {
			restore = a.undos[undos].OnAction
		}
	}
	changed(t, a, tt, nil, nil)
	return restore
}

// A record that is made in the group of a goal is among the tasks of the goal,
// and the goal no longer has it once that is undone.
func TestNewRecordInTheGroupOfATwoWayRelation(t *testing.T) {
	for name, rows := range map[string]bool{"files": false, "rows": true} {
		t.Run(name, func(t *testing.T) {
			more := map[string]string{}
			a, tt := twoWaySpace(t, func(tasks, _ *database.Database) {
				board := tasks.Views[0].Clone()
				board.ID, board.Name, board.Type = "v_goals", "Goals", database.ViewBoard
				board.Group = &database.GroupConfig{PropertyID: "p_rel"}
				tasks.Views, tasks.ActiveView = append(tasks.Views, board), board.ID
				if rows {
					more["Goals/g.md"] = rowsOf(tasks)
				}
			}, more)
			openAt(t, a, tt, "Tasks.db.md")
			add := ""
			for _, x := range tt.AccessAll() {
				if x.Role == ui.RoleButton && strings.HasPrefix(x.Name, "在此分组新建") && strings.Contains(x.Name, "Goals/g") {
					add = x.Name
				}
			}
			b, ok := tt.AccessByRole(ui.RoleButton, add)
			if !ok {
				t.Fatalf("no group: %q", tt.Texts())
			}
			tt.ClickAt(ui.Point{X: b.Bounds.X + b.Bounds.W/2, Y: b.Bounds.Y + b.Bounds.H/2})
			settle(tt)
			changed(t, a, tt, nil, nil)
			before, both := "Tasks/a", "Tasks/a Tasks/未命名记录"
			if rows {
				before, both = "A", "A 未命名记录"
			}
			want := func(when, back string) {
				t.Helper()
				if got := linksIn(t, a, "Goals.db.md", "p_back"); got["g"] != back {
					t.Errorf("%s: the goal has the tasks %q, not %q", when, got["g"], back)
				}
			}
			want("created", both)
			if got := linksIn(t, a, "Tasks.db.md", "p_rel"); got["未命名记录"] != "Goals/g" {
				t.Errorf("the tasks have the goals %q", got)
			}
			undo(t, a, tt)
			want("undone", before)
			redo(t, a, tt)
			want("done again", both)
		})
	}
}

// A record that is deleted takes along the links to it. They are back when it
// is, by undo or from Recently Deleted.
func TestDeletedRecordOfATwoWayRelation(t *testing.T) {
	want := func(t *testing.T, a *App, when, back string) {
		t.Helper()
		if got := linksIn(t, a, "Goals.db.md", "p_back"); got["g"] != back {
			t.Errorf("%s: the goal has the tasks %q, not %q", when, got["g"], back)
		}
	}
	t.Run("rows", func(t *testing.T) {
		more := map[string]string{}
		a, tt := twoWaySpace(t, func(tasks, _ *database.Database) { more["Goals/g.md"] = rowsOf(tasks) }, more)
		openAt(t, a, tt, "Tasks.db.md")
		remove(t, a, tt, "r1")
		want(t, a, "deleted", "")
		undo(t, a, tt)
		want(t, a, "undone", "A")
		redo(t, a, tt)
		want(t, a, "done again", "")
	})
	t.Run("files", func(t *testing.T) {
		a, tt := twoWaySpace(t, nil, nil)
		a.trashFile = os.Remove
		openAt(t, a, tt, "Tasks.db.md")
		remove(t, a, tt, "Tasks/a.md")
		want(t, a, "deleted", "")
		create(t, a, tt, "a", nil)
		want(t, a, "another one", "")
		items, err := a.bin.List(a.services.Now())
		if err != nil || len(items) != 1 {
			t.Fatalf("deleted are %v, %v", items, err)
		}
		a.restoreDeleted(items[0])
		settle(tt)
		want(t, a, "restored", "Tasks/a 2")
	})
	t.Run("files, taken back at once", func(t *testing.T) {
		a, tt := twoWaySpace(t, nil, nil)
		a.trashFile = os.Remove
		openAt(t, a, tt, "Tasks.db.md")
		remove(t, a, tt, "Tasks/a.md")
		want(t, a, "deleted", "")
		undoMove(t, tt)
		want(t, a, "restored", "Tasks/a")
		if got := linksIn(t, a, "Tasks.db.md", "p_rel"); got["a"] != "Goals/g" {
			t.Errorf("the tasks have the goals %q", got)
		}
	})
	t.Run("could not be deleted", func(t *testing.T) {
		a, tt := twoWaySpace(t, nil, nil)
		a.trashFile = func(string) error { return errors.New("no trash") }
		openAt(t, a, tt, "Tasks.db.md")
		remove(t, a, tt, "Tasks/a.md")
		want(t, a, "still there", "Tasks/a")
		if a.doc.dbView.Store.RecordByPath("Tasks/a.md") == nil {
			t.Error("the record is not shown")
		}
	})
	t.Run("locked goal", func(t *testing.T) {
		a, tt := twoWaySpace(t, nil, nil)
		a.trashFile = os.Remove
		a.state.ActiveSpace().SetReadOnly("Goals/g.md", true)
		openAt(t, a, tt, "Tasks.db.md")
		remove(t, a, tt, "Tasks/a.md")
		want(t, a, "locked", "Tasks/a")
	})
}

// A locked record keeps its links also when the store that would change them
// has not been drawn yet.
func TestLockedRecordOnTheOtherSideOfARelation(t *testing.T) {
	a, tt := twoWaySpace(t, nil, nil)
	sp := a.state.ActiveSpace()
	openAt(t, a, tt, "Tasks.db.md")
	tasks := a.doc
	a.openSplit(sp, "Goals/h.md", false, false)
	settle(tt)
	page := a.doc
	a.activateDocument(tasks)
	settle(tt)
	sp.SetReadOnly("Goals/g.md", true)
	before := spaceFiles(t, sp)["Goals/g.md"]
	a.invalidatePageDBCache(sp.ID)
	if st, _, _ := a.owningDatabaseFor(page); st == nil {
		t.Fatal("the page is no record")
	}
	relate(t, a, tt, "Tasks/a.md", "p_rel")
	if got := spaceFiles(t, sp)["Goals/g.md"]; got != before {
		t.Errorf("the locked goal is\n%s\nit was\n%s", got, before)
	}
}

// A new record is not linked to what linked to one of its name, which another
// program deleted.
func TestNewRecordNamedLikeOneThatIsGone(t *testing.T) {
	gone := map[string]string{"Goals/h.md": "---\nback:\n  - \"[[Tasks/c]]\"\n  - \"[[Tasks/b]]\"\n---\n\n# H\n"}
	a, tt := twoWaySpace(t, nil, gone)
	openAt(t, a, tt, "Tasks.db.md")
	create(t, a, tt, "c", map[string]database.Value{"p_rel": database.ListValue("Goals/g")})
	if got := linksIn(t, a, "Goals.db.md", "p_back"); got["h"] != "Tasks/b" || got["g"] != "Tasks/a Tasks/c" {
		t.Errorf("the goals have %q", got)
	}
}

// Records of one database that link to each other are written when one of them
// comes or goes, whether they are open or not.
func TestRelatedRecordsOfOneDatabase(t *testing.T) {
	a, tt := twoWaySpace(t, func(tasks, _ *database.Database) {
		tasks.Properties = append(tasks.Properties,
			database.Property{ID: "p_next", Key: "next", Name: "Next", Type: database.PropRelation, Relation: &database.RelationConfig{TargetDB: "Tasks.db.md", SyncedPropID: "p_prev"}},
			database.Property{ID: "p_prev", Key: "prev", Name: "Previous", Type: database.PropRelation, Relation: &database.RelationConfig{TargetDB: "Tasks.db.md", SyncedPropID: "p_next"}})
	}, nil)
	a.trashFile = os.Remove
	sp := a.state.ActiveSpace()
	openAt(t, a, tt, "Tasks.db.md")
	tasks := a.doc
	a.openSplit(sp, "Tasks/b.md", false, false)
	settle(tt)
	a.activateDocument(tasks)
	settle(tt)
	create(t, a, tt, "c", map[string]database.Value{"p_next": database.ListValue("Tasks/a", "Tasks/b")})
	if got := linksIn(t, a, "Tasks.db.md", "p_prev"); got["a"] != "Tasks/c" || got["b"] != "Tasks/c" {
		t.Errorf("created: %q", got)
	}
	remove(t, a, tt, "Tasks/c.md")
	if got := linksIn(t, a, "Tasks.db.md", "p_prev"); got["a"] != "" || got["b"] != "" {
		t.Errorf("deleted: %q", got)
	}
}

// The properties above the page of a task know what is not saved yet in the
// page of another one, from which they take a goal.
func TestPropertiesOfAPageBesideAnUnsavedOne(t *testing.T) {
	a, tt := twoWaySpace(t, func(_, goals *database.Database) {
		goals.Properties[len(goals.Properties)-1].Relation.LimitOne = true
	}, nil)
	sp := a.state.ActiveSpace()
	openAt(t, a, tt, "Tasks/a.md")
	a.toggleAutosave()
	links := database.FMValue{Kind: database.FMList, List: []string{"[[Goals/g]]", "[[Goals/h]]"}}
	a.doc.changeProperties(func(fm *database.FrontmatterDoc) { fm.Set("goals", links) }, "")
	a.openSplit(sp, "Tasks/b.md", false, false)
	settle(tt)
	page := a.residentDocument(sp.ID, "Tasks/b.md")
	st, id, db := a.owningDatabaseFor(page)
	if st == nil {
		t.Fatal("the page has no database")
	}
	affected, err := st.SetCell(id, "p_rel", database.ListValue("Goals/g"))
	if err != nil {
		t.Fatal(err)
	}
	a.databaseOptionsForStore(sp, st, db, page).OnChanged(affected)
	settle(tt)
	a.toggleAutosave()
	if !a.flush() {
		t.Fatalf("not saved: %q", a.notices)
	}
	if got := linksIn(t, a, "Tasks.db.md", "p_rel"); got["a"] != "Goals/h" || got["b"] != "Goals/g" {
		t.Errorf("the tasks have the goals %q", got)
	}
}

// Imported records are among the links of what they link to, in one step of the
// other database.
func TestImportIntoATwoWayRelation(t *testing.T) {
	a, tt := twoWaySpace(t, nil, nil)
	sp := a.state.ActiveSpace()
	file := filepath.Join(t.TempDir(), "tasks.csv")
	if err := os.WriteFile(file, []byte("名称,Goals\nc,Goals/h\nd,Goals/h\ne,Goals/g\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	openAt(t, a, tt, "Goals.db.md")
	goals := a.doc
	a.openSplit(sp, "Tasks.db.md", false, false)
	settle(tt)
	if _, _, err := a.importCSVFromPath(sp, "", file, a.doc); err != nil {
		t.Fatal(err)
	}
	settle(tt)
	if got := linksIn(t, a, "Goals.db.md", "p_back"); got["h"] != "Tasks/c Tasks/d" || got["g"] != "Tasks/a Tasks/e" {
		t.Errorf("the goals have %q", got)
	}
	a.activateDocument(goals)
	settle(tt)
	undo(t, a, tt)
	if got := linksIn(t, a, "Tasks.db.md", "p_rel"); got["a"] != "Goals/g" || got["c"]+got["d"]+got["e"] != "" {
		t.Errorf("undone in the goals: the tasks have %q", got)
	}
}

// An agent that adds and deletes records changes both sides, too.
func TestAgentChangesATwoWayRelation(t *testing.T) {
	a, _ := twoWaySpace(t, nil, map[string]string{"Goals/h.md": "---\nback:\n  - \"[[Tasks/c]]\"\n---\n\n# H\n"})
	a.trashFile = os.Remove
	run := func(args, g, h string) {
		t.Helper()
		if _, err := a.ctlDatabaseRecords([]byte(args)); err != nil {
			t.Fatal(err)
		}
		if got := linksIn(t, a, "Goals.db.md", "p_back"); got["g"] != g || got["h"] != h {
			t.Errorf("%s: the goals have %q", args, got)
		}
	}
	run(`{"path":"Tasks.db.md","op":"add","title":"c","fields":{"Goals":["Goals/g"]}}`, "Tasks/a Tasks/c", "")
	run(`{"path":"Tasks.db.md","op":"delete","record":"Tasks/a.md"}`, "Tasks/c", "")
}

// goalRows keeps the goals of twoWaySpace in the file of their database, where
// they have the titles. The first has the task a.
func goalRows(titles ...string) func(tasks, goals *database.Database) {
	return func(_, goals *database.Database) {
		goals.Source.Type = database.SourceInline
		for i, title := range titles {
			goals.InlineRows = append(goals.InlineRows, &database.Record{ID: goalID(i + 1), Title: title})
		}
		goals.InlineRows[0].Props = map[string]database.Value{"p_back": database.ListValue("Tasks/a")}
	}
}

func goalID(n int) string { return strings.Repeat("0", 23) + strconv.Itoa(n) }

// retitle gives a row of the database shown another title, as its view does.
func retitle(t *testing.T, a *App, tt *ui.Tester, id, title string) {
	t.Helper()
	st := a.doc.dbView.Store
	affected, err := st.SetCell(id, st.Database().TitleProperty().ID, database.TextValue(title))
	changed(t, a, tt, affected, err)
}

// Links to a row follow when it gets another title, in records and views of
// other databases, open or not, and back when that is undone. Those that are
// locked stay as they are, as does what is called like the row.
func TestLinksFollowARenamedRow(t *testing.T) {
	for _, name := range []string{"closed", "open", "rows", "record open", "locked record", "locked database"} {
		t.Run(name, func(t *testing.T) {
			goal := database.ListValue("g")
			a, tt := twoWaySpace(t, func(tasks, goals *database.Database) {
				goalRows("g", "h")(tasks, goals)
				tasks.Properties = append(tasks.Properties, database.Property{ID: "p_team", Key: "team", Name: "Team", Type: database.PropRelation, Relation: &database.RelationConfig{TargetDB: "Teams.db.md"}})
				view := &tasks.Views[0]
				view.Filter = &database.FilterGroup{Conjunction: "or", Rules: []database.FilterRule{
					{PropertyID: "p_rel", Op: database.OpContains, Value: goal.Clone()}, {PropertyID: "p_team", Op: database.OpContains, Value: goal.Clone()}}}
				if name == "rows" {
					tasks.Source.Type = database.SourceInline
					tasks.InlineRows = []*database.Record{{ID: "r1", Title: "A", Props: map[string]database.Value{"p_rel": goal.Clone(), "p_team": goal.Clone()}}}
					goals.InlineRows[0].Props["p_back"] = database.ListValue("A")
				}
			}, map[string]string{
				"Tasks/a.md":  "---\ngoals: # of the year\n  - \"[[g]]\"\nteam: \"[[g]]\"\n---\n\n# A\n\n[[g]]\n",
				"Teams.db.md": encodedDatabase(t, "", relationDatabase("Teams", database.SourceConfig{Type: database.SourceFolder}, "")),
			})
			sp := a.state.ActiveSpace()
			openAt(t, a, tt, "Goals.db.md")
			goals := a.doc
			if rel := map[string]string{"open": "Tasks.db.md", "record open": "Tasks/a.md"}[name]; rel != "" {
				a.openSplit(sp, rel, false, false)
				settle(tt)
				a.activateDocument(goals)
				settle(tt)
			}
			switch name {
			case "locked record":
				sp.SetReadOnly("Tasks/a.md", true)
			case "locked database":
				sp.SetReadOnly("Tasks.db.md", true)
			}
			before := spaceFiles(t, sp)
			check := func(when, title string) {
				t.Helper()
				inRecord, inView := title, title
				switch name {
				case "locked record":
					inRecord = "g"
				case "locked database":
					inView = "g"
				}
				if got := linksIn(t, a, "Tasks.db.md", "p_rel")["a"]; got != inRecord {
					t.Errorf("%s: the task has the goal %q, not %q", when, got, inRecord)
				}
				if got := linksIn(t, a, "Tasks.db.md", "p_team")["a"]; got != "g" {
					t.Errorf("%s: the task has the team %q", when, got)
				}
				rules := readDatabase(t, sp, "Tasks.db.md").Views[0].Filter.Rules
				if got := rules[0].Value.List[0]; got != inView {
					t.Errorf("%s: the filter has the goal %q, not %q", when, got, inView)
				}
				if got := rules[1].Value.List[0]; got != "g" {
					t.Errorf("%s: the filter has the team %q", when, got)
				}
				if d := a.residentDocument(sp.ID, "Tasks.db.md"); name == "open" {
					if got := d.dbView.Store.Records()[0].Props["p_rel"].List; d.conflict || len(got) != 1 || got[0] != title {
						t.Errorf("%s: the open database has %q, conflict %v", when, got, d.conflict)
					}
				}
			}
			retitle(t, a, tt, goalID(1), "Read more")
			check("renamed", "Read more")
			if name == "closed" {
				if text := spaceFiles(t, sp)["Tasks/a.md"]; text != strings.Replace(before["Tasks/a.md"], "[[g]]", "[[Read more]]", 1) {
					t.Errorf("the task is\n%s", text)
				}
			}
			undo(t, a, tt)
			check("undone", "g")
			redo(t, a, tt)
			check("done again", "Read more")
			if len(a.notices) > 0 {
				t.Errorf("told %q", a.notices)
			}
		})
	}
}

// What a step of the other database brings back has the title of now.
func TestUndoOfALinkToARenamedRow(t *testing.T) {
	a, tt := twoWaySpace(t, goalRows("g", "h"), map[string]string{"Tasks/a.md": "---\ngoals:\n  - \"[[g]]\"\n---\n\n# A\n"})
	sp := a.state.ActiveSpace()
	openAt(t, a, tt, "Goals.db.md")
	goals := a.doc
	a.openSplit(sp, "Tasks.db.md", false, false)
	settle(tt)
	tasks := a.doc
	relate(t, a, tt, "Tasks/a.md", "p_rel", "h")
	a.activateDocument(goals)
	settle(tt)
	retitle(t, a, tt, goalID(1), "Read more")
	a.activateDocument(tasks)
	settle(tt)
	undo(t, a, tt)
	if got := linksIn(t, a, "Tasks.db.md", "p_rel")["a"]; got != "Read more" {
		t.Errorf("the task has the goal %q", got)
	}
	if got := linksIn(t, a, "Goals.db.md", "p_back"); got["read more"] != "Tasks/a" || got["h"] != "" {
		t.Errorf("the goals have %q", got)
	}
}

// A database that a page shows is renamed in as one in an editor.
func TestLinksFollowARenamedRowOnAPage(t *testing.T) {
	a, tt := twoWaySpace(t, goalRows("g"), map[string]string{
		"Tasks/a.md": "---\ngoals:\n  - \"[[g]]\"\n---\n\n# A\n",
		"Page.md":    "# Page\n" + databaseEmbed("Goals.db.md") + databaseEmbed("Tasks.db.md"),
	})
	openAt(t, a, tt, "Page.md")
	st, opts, _, err := a.loadDatabaseFor(a.doc, "Goals.db.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		change func() ([]string, error)
		want   string
	}{
		{func() ([]string, error) {
			return st.SetCell(goalID(1), st.Database().TitleProperty().ID, database.TextValue("Read more"))
		}, "Read more"},
		{func() ([]string, error) { paths, _ := st.Undo(); return paths, nil }, "g"},
	} {
		affected, err := step.change()
		if err != nil {
			t.Fatal(err)
		}
		opts.OnChanged(affected)
		settle(tt)
		if !a.flush() {
			t.Fatal(a.notices)
		}
		if got := linksIn(t, a, "Goals.db.md", "p_back"); got[strings.ToLower(step.want)] != "Tasks/a" {
			t.Errorf("the goals have %q", got)
		}
		if got := linksIn(t, a, "Tasks.db.md", "p_rel")["a"]; got != step.want {
			t.Errorf("the task has the goal %q, not %q", got, step.want)
		}
		if now, _, _, err := a.loadDatabaseFor(a.doc, "Goals.db.md"); err != nil || now != st {
			t.Errorf("the page shows another store, %v", err)
		}
	}
	if len(a.notices) > 0 {
		t.Errorf("told %q", a.notices)
	}
}

// Of several rows with one title, as new ones have, a link leads to the one
// that was picked, in both databases, and shows the title.
func TestLinksToRowsOfOneTitle(t *testing.T) {
	a, tt := twoWaySpace(t, func(tasks, goals *database.Database) {
		goalRows("未命名记录", "未命名记录")(tasks, goals)
		tasks.Views[0].Group = &database.GroupConfig{PropertyID: "p_rel"}
	}, map[string]string{"Tasks/a.md": "---\ngoals:\n  - \"[[未命名记录]]\"\n---\n\n# A\n"})
	sp := a.state.ActiveSpace()
	check := func(when, first, second string, tasks map[string]string) {
		t.Helper()
		rows := readDatabase(t, sp, "Goals.db.md").InlineRows
		for i, want := range []string{first, second} {
			if got := strings.Join(rows[i].Props["p_back"].List, " "); got != want {
				t.Errorf("%s: goal %d has the tasks %q, not %q", when, i+1, got, want)
			}
		}
		got := linksIn(t, a, "Tasks.db.md", "p_rel")
		for task, want := range tasks {
			if got[task] != want {
				t.Errorf("%s: the task %s has the goal %q, not %q", when, task, got[task], want)
			}
		}
	}
	openAt(t, a, tt, "Goals.db.md")
	relate(t, a, tt, goalID(2), "p_back", "Tasks/b")
	check("linked", "Tasks/a", "Tasks/b", map[string]string{"a": "未命名记录", "b": goalID(2)})

	openAt(t, a, tt, "Tasks.db.md")
	relate(t, a, tt, "Tasks/b.md", "p_rel")
	check("unlinked", "Tasks/a", "", map[string]string{"a": "未命名记录", "b": ""})
	relate(t, a, tt, "Tasks/b.md", "p_rel", goalID(2))
	check("picked", "Tasks/a", "Tasks/b", nil)
	if tt.HasText(goalID(2)) || !tt.HasText("未命名记录") {
		t.Errorf("shown are %q", tt.Texts())
	}

	openAt(t, a, tt, "Goals.db.md")
	retitle(t, a, tt, goalID(1), "Read")
	check("first renamed", "Tasks/a", "Tasks/b", map[string]string{"a": "Read", "b": "未命名记录"})
	undo(t, a, tt)
	check("undone", "Tasks/a", "Tasks/b", map[string]string{"a": "未命名记录", "b": goalID(2)})
	remove(t, a, tt, goalID(1))
	if got := linksIn(t, a, "Tasks.db.md", "p_rel"); got["a"] != "" || got["b"] != "未命名记录" {
		t.Errorf("first deleted: the tasks have the goals %q", got)
	}
	undo(t, a, tt)
	check("back", "Tasks/a", "Tasks/b", map[string]string{"a": "未命名记录", "b": goalID(2)})
}

// clickOn clicks the element of the database shown that screen readers call so.
func clickOn(t *testing.T, tt *ui.Tester, role ui.AccessRole, name string) {
	t.Helper()
	e, ok := tt.AccessByRole(role, name)
	if !ok {
		t.Fatalf("no %q", name)
	}
	tt.ClickAt(ui.Point{X: e.Bounds.X + e.Bounds.W/2, Y: e.Bounds.Y + e.Bounds.H/2})
}

// A new row takes no links from one whose title differs in case only.
func TestNewRowNamedLikeAnotherInOtherLetters(t *testing.T) {
	post := func(t *testing.T, a *App, tt *ui.Tester, title string) {
		openAt(t, a, tt, "Goals.db.md")
		clickOn(t, tt, ui.RoleTextField, "快速发布")
		tt.Frame()
		tt.Type(title)
		tt.Key(0, ui.KeyEnter)
		settle(tt)
		if !a.flush() {
			t.Fatalf("not saved: %q", a.notices)
		}
	}
	agent := func(t *testing.T, a *App, _ *ui.Tester, title string) {
		if _, err := a.ctlDatabaseRecords([]byte(`{"path":"Goals.db.md","op":"add","title":"` + title + `"}`)); err != nil {
			t.Fatal(err)
		}
	}
	for name, add := range map[string]func(*testing.T, *App, *ui.Tester, string){"posted": post, "by an agent": agent} {
		t.Run(name, func(t *testing.T) {
			a, tt := twoWaySpace(t, func(tasks, goals *database.Database) {
				goalRows("api", "h")(tasks, goals)
				goals.Views = []database.ViewConfig{{ID: "feed", Name: "Feed", Type: database.ViewFeed, Primary: true, Feed: &database.FeedViewConfig{}}}
				goals.ActiveView = "feed"
			}, map[string]string{
				"Tasks/a.md": "---\ngoals:\n  - \"[[api]]\"\n---\n\n# A\n",
				"Tasks/b.md": "---\ngoals:\n  - \"[[Gone]]\"\n---\n\n# B\n",
			})
			add(t, a, tt, "API")
			add(t, a, tt, "gone")
			if got := linksIn(t, a, "Tasks.db.md", "p_rel"); got["a"] != "api" || got["b"] != "" {
				t.Errorf("the tasks have the goals %q", got)
			}
			if rows := readDatabase(t, a.state.ActiveSpace(), "Goals.db.md").InlineRows; len(rows) != 4 || len(rows[2].Props["p_back"].List) > 0 {
				t.Errorf("the goals are %v", rows)
			}
		})
	}
}

// syncCounter counts what a database tells the others.
type syncCounter struct {
	*appRelationHost
	links, titles int
}

func (c *syncCounter) SyncExternalRelation(root, target, prop string, deltas ...database.RelationDelta) ([]string, error) {
	c.links++
	return c.appRelationHost.SyncExternalRelation(root, target, prop, deltas...)
}

func (c *syncCounter) FollowRows(rel string, refs map[string]string) {
	c.titles++
	c.appRelationHost.FollowRows(rel, refs)
}

// Several records that are deleted at once tell the other database once, which
// may have to read all its records for that. The links to a row that stays
// lead to it still.
func TestDeletingRecordsOfATwoWayRelationAtOnce(t *testing.T) {
	for _, rows := range []bool{false, true} {
		t.Run(map[bool]string{false: "files", true: "rows"}[rows], func(t *testing.T) {
			more := map[string]string{
				"Goals/g.md": "---\nback:\n  - \"[[Tasks/a]]\"\n  - \"[[Tasks/c]]\"\n---\n\n# G\n",
				"Goals/h.md": "---\nback:\n  - \"[[Tasks/b]]\"\n---\n\n# H\n",
				"Tasks/b.md": "---\ngoals:\n  - \"[[Goals/h]]\"\n---\n\n# B\n",
				"Tasks/c.md": "---\ngoals:\n  - \"[[Goals/g]]\"\n---\n\n# C\n",
			}
			left, stays := "Tasks/c", "C"
			a, tt := twoWaySpace(t, func(tasks, _ *database.Database) {
				if !rows {
					return
				}
				left, stays = "y", "y"
				tasks.Source.Type = database.SourceInline
				tasks.InlineRows = nil
				for i, title := range []string{"x", "x", "y"} {
					goal := database.ListValue([]string{"Goals/g", "Goals/h", "Goals/g"}[i])
					tasks.InlineRows = append(tasks.InlineRows, &database.Record{ID: goalID(i + 1), Title: title, Props: map[string]database.Value{"p_rel": goal}})
				}
				more["Goals/g.md"] = "---\nback:\n  - \"[[x]]\"\n  - \"[[y]]\"\n---\n\n# G\n"
				more["Goals/h.md"] = "---\nback:\n  - \"[[" + goalID(2) + "]]\"\n---\n\n# H\n"
			}, more)
			a.trashFile = os.Remove
			openAt(t, a, tt, "Tasks.db.md")
			st := a.doc.dbView.Store
			count := &syncCounter{appRelationHost: &appRelationHost{app: a, sp: a.state.ActiveSpace(), src: st}}
			st.SetRelationSyncer(count)
			clickOn(t, tt, ui.RoleCheckBox, "全选")
			settle(tt)
			clickOn(t, tt, ui.RoleCheckBox, stays)
			settle(tt)
			clickOn(t, tt, ui.RoleButton, "移到废纸篓")
			settle(tt)
			if !a.flush() {
				t.Fatalf("not saved: %q", a.notices)
			}
			if n := len(st.Records()); n != 1 {
				t.Fatalf("%d records are left", n)
			}
			if count.links != 1 || count.titles > 1 {
				t.Errorf("told %d times of links and %d times of titles", count.links, count.titles)
			}
			if got := linksIn(t, a, "Goals.db.md", "p_back"); got["g"] != left || got["h"] != "" {
				t.Errorf("the goals have the tasks %q", got)
			}
			if !rows {
				return
			}
			undo(t, a, tt)
			undo(t, a, tt)
			if got := linksIn(t, a, "Goals.db.md", "p_back"); got["g"] != "y x" || got["h"] != goalID(2) {
				t.Errorf("undone: the goals have the tasks %q", got)
			}
		})
	}
}

// Records that are back together, or could not be deleted together, are linked
// to again at once. That is no step to undo in the other database, and neither
// is that they went.
func TestRestoringRecordsOfATwoWayRelationAtOnce(t *testing.T) {
	both := map[string]string{
		"Goals/g.md": "---\nback:\n  - \"[[Tasks/a]]\"\n  - \"[[Tasks/b]]\"\n---\n\n# G\n",
		"Tasks/b.md": "---\ngoals:\n  - \"[[Goals/g]]\"\n---\n\n# B\n",
	}
	open := func(t *testing.T) (*App, *ui.Tester, *database.History, *syncCounter) {
		a, tt := twoWaySpace(t, nil, both)
		openAt(t, a, tt, "Tasks.db.md")
		tasks := a.doc
		count := &syncCounter{appRelationHost: &appRelationHost{app: a, sp: a.state.ActiveSpace(), src: tasks.dbView.Store}}
		tasks.dbView.Store.SetRelationSyncer(count)
		a.openSplit(a.state.ActiveSpace(), "Goals.db.md", false, false)
		settle(tt)
		goals := a.doc.dbView.Store.History()
		a.activateDocument(tasks)
		settle(tt)
		return a, tt, goals, count
	}
	check := func(t *testing.T, a *App, tt *ui.Tester, goals *database.History, count *syncCounter, times, steps int, back string) {
		t.Helper()
		settle(tt)
		if !a.flush() {
			t.Fatalf("not saved: %q", a.notices)
		}
		if got := linksIn(t, a, "Goals.db.md", "p_back"); got["g"] != back || goals.Len() != steps {
			t.Errorf("the goal has the tasks %q after %d steps", got["g"], goals.Len())
		}
		if count.links != times {
			t.Errorf("told %d times, not %d", count.links, times)
		}
	}
	t.Run("restored", func(t *testing.T) {
		a, tt, goals, count := open(t)
		a.trashFile = os.Remove
		a.trashGroup([]string{"Tasks/a.md", "Tasks/b.md"})
		restore := a.undos[len(a.undos)-1].OnAction
		settle(tt)
		writeSpaceFiles(t, a.state.ActiveSpace(), map[string]string{"Tasks/a.md": "# A\n", "Tasks/b.md": "# B\n"})
		restore()
		check(t, a, tt, goals, count, 1, 0, "Tasks/a Tasks/b Tasks/a 2 Tasks/b 2")
	})
	t.Run("restored in the table", func(t *testing.T) {
		a, tt, goals, count := open(t)
		a.trashFile = os.Remove
		clickOn(t, tt, ui.RoleCheckBox, "全选")
		settle(tt)
		clickOn(t, tt, ui.RoleButton, "移到废纸篓")
		check(t, a, tt, goals, count, 1, 0, "")
		undoMove(t, tt)
		check(t, a, tt, goals, count, 2, 0, "Tasks/a Tasks/b")
	})
	t.Run("could not be deleted", func(t *testing.T) {
		a, tt, goals, count := open(t)
		a.trashFile = func(string) error { return errors.New("no trash") }
		clickOn(t, tt, ui.RoleCheckBox, "全选")
		settle(tt)
		clickOn(t, tt, ui.RoleButton, "移到废纸篓")
		check(t, a, tt, goals, count, 2, 0, "Tasks/a Tasks/b")
	})
}

// The links of a record that is back stay on both sides when the user undoes the
// steps in the other database, and undo goes on with what the user did before
// the record was deleted. It does not while a record is still gone.
func TestUndoAfterARecordIsBack(t *testing.T) {
	both := func(t *testing.T, a *App, g, h string) {
		t.Helper()
		tasks, goals := linksIn(t, a, "Tasks.db.md", "p_rel"), linksIn(t, a, "Goals.db.md", "p_back")
		var want []string
		if g != "" {
			want = append(want, "Goals/g")
		}
		if h != "" {
			want = append(want, "Goals/h")
		}
		of := strings.Fields(tasks["a"])
		slices.Sort(of)
		if goals["g"] != g || goals["h"] != h || !slices.Equal(of, want) {
			t.Fatalf("the tasks have %q and the goals %q", tasks, goals)
		}
	}
	for _, stays := range []bool{false, true} {
		t.Run(map[bool]string{false: "restored", true: "could not be deleted"}[stays], func(t *testing.T) {
			a, tt := twoWaySpace(t, nil, nil)
			openAt(t, a, tt, "Tasks.db.md")
			tasks := a.doc
			a.openSplit(a.state.ActiveSpace(), "Goals.db.md", false, false)
			settle(tt)
			goals := a.doc
			relate(t, a, tt, "Goals/h.md", "p_back", "Tasks/a")
			both(t, a, "Tasks/a", "Tasks/a")
			if a.trashFile = os.Remove; stays {
				a.trashFile = func(string) error { return errors.New("no trash") }
			}
			remove(t, a, tt, "Goals/g.md")
			if !stays {
				if goals.dbView.Store.UndoBlockedMessage() == "" {
					t.Error("undo goes on while the record is gone")
				}
				undoMove(t, tt)
				if !a.flush() {
					t.Fatalf("not saved: %q", a.notices)
				}
			}
			both(t, a, "Tasks/a", "Tasks/a")
			undo(t, a, tt)
			both(t, a, "Tasks/a", "")
			a.activateDocument(tasks)
			settle(tt)
			for a.doc.dbView.Store.History().CanUndo() {
				undo(t, a, tt)
				if got := linksIn(t, a, "Goals.db.md", "p_back"); got["g"] != "Tasks/a" {
					t.Fatalf("the goals have the tasks %q", got)
				}
			}
		})
	}
}

// A goal with room for one task keeps the one it got while its former one was
// gone, which is back without the goal.
func TestRestoredRecordWhoseGoalHasAnother(t *testing.T) {
	a, tt := twoWaySpace(t, func(_, goals *database.Database) {
		goals.Properties[len(goals.Properties)-1].Relation.LimitOne = true
	}, map[string]string{"Tasks/a.md": "---\ngoals:\n  - \"[[Goals/g]]\"\n  - \"[[Goals/h]]\"\n---\n\n# A\n", "Goals/h.md": "---\nback:\n  - \"[[Tasks/a]]\"\n---\n\n# H\n"})
	a.trashFile = os.Remove
	openAt(t, a, tt, "Tasks.db.md")
	remove(t, a, tt, "Tasks/a.md")
	relate(t, a, tt, "Tasks/b.md", "p_rel", "Goals/g")
	undoMove(t, tt)
	if !a.flush() {
		t.Fatalf("not saved: %q", a.notices)
	}
	if got := linksIn(t, a, "Tasks.db.md", "p_rel"); got["a"] != "Goals/h" || got["b"] != "Goals/g" {
		t.Errorf("the tasks have the goals %q", got)
	}
	if got := linksIn(t, a, "Goals.db.md", "p_back"); got["g"] != "Tasks/b" || got["h"] != "Tasks/a" {
		t.Errorf("the goals have the tasks %q", got)
	}
}

// A record that is back keeps its link to a goal with room for one task where no
// other task has the goal, whatever the goal's own column says.
func TestRestoredRecordKeepsItsGoal(t *testing.T) {
	one := func(_, goals *database.Database) {
		goals.Properties[len(goals.Properties)-1].Relation.LimitOne = true
	}
	for _, c := range []struct {
		name   string
		change func(tasks, goals *database.Database)
		more   map[string]string
		while  func(t *testing.T, a *App, tt *ui.Tester) // the record is gone
	}{
		{"linked by its title", one, map[string]string{"Goals/g.md": "---\nback:\n  - \"[[a]]\"\n---\n\n# G\n"}, nil},
		{"the column leads elsewhere now", func(tasks, goals *database.Database) {
			one(tasks, goals)
			goals.Properties[len(goals.Properties)-1].Relation.TargetDB = "Teams.db.md"
		}, map[string]string{
			"Teams.db.md": encodedDatabase(t, "", database.NewDefault("Teams", database.SourceConfig{Type: database.SourceFolder})),
			"Teams/x.md":  "# X\n",
			"Goals/g.md":  "---\nback:\n  - \"[[Teams/x]]\"\n---\n\n# G\n",
		}, nil},
		{"the other task is gone", one, nil, func(t *testing.T, a *App, tt *ui.Tester) {
			relate(t, a, tt, "Tasks/b.md", "p_rel", "Goals/g")
			a.trash("Tasks/b.md")
			settle(tt)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, tt := twoWaySpace(t, c.change, c.more)
			a.trashFile = os.Remove
			openAt(t, a, tt, "Tasks.db.md")
			was := linksIn(t, a, "Goals.db.md", "p_back")["g"]
			restore := remove(t, a, tt, "Tasks/a.md")
			if c.while != nil {
				c.while(t, a, tt)
			}
			restore()
			settle(tt)
			if task, goal := linksIn(t, a, "Tasks.db.md", "p_rel")["a"], linksIn(t, a, "Goals.db.md", "p_back")["g"]; task != "Goals/g" || goal != was {
				t.Errorf("the task has %q and the goal %q", task, goal)
			}
		})
	}
	t.Run("in a copy of the database", func(t *testing.T) {
		a, tt := twoWaySpace(t, one, nil)
		a.trashFile = os.Remove
		sp := a.state.ActiveSpace()
		a.copied = []place{{sp.ID, "Tasks.db.md"}, {sp.ID, "Tasks"}}
		a.pasteInto(sp, "", "")
		settle(tt)
		openAt(t, a, tt, "Tasks 2.db.md")
		before := mustRead(t, sp.Root, "Tasks 2/a.md")
		remove(t, a, tt, "Tasks 2/a.md")()
		settle(tt)
		if got := mustRead(t, sp.Root, "Tasks 2/a.md"); got != before {
			t.Errorf("the record was\n%s\nit is\n%s", before, got)
		}
	})
}

// Undoing and redoing a change in the other database takes back that change
// only: the links of a record that went or came back meanwhile stay as they are.
func TestUndoOfALinkBesideThoseOfADeletedRecord(t *testing.T) {
	a, tt := twoWaySpace(t, nil, map[string]string{"Tasks/c.md": "# C\n"})
	a.trashFile = os.Remove
	openAt(t, a, tt, "Tasks.db.md")
	restore := remove(t, a, tt, "Tasks/a.md")
	openAt(t, a, tt, "Goals.db.md")
	check := func(when, a1, c, g string) {
		t.Helper()
		if !a.flush() {
			t.Fatalf("not saved: %q", a.notices)
		}
		tasks, goals := linksIn(t, a, "Tasks.db.md", "p_rel"), linksIn(t, a, "Goals.db.md", "p_back")
		if tasks["a"] != a1 || tasks["c2"]+tasks["c"] != c || goals["g"] != g {
			t.Errorf("%s: the tasks have %q and the goals %q", when, tasks, goals)
		}
	}
	relate(t, a, tt, "Goals/g.md", "p_back", "Tasks/c")
	check("linked", "", "Goals/g", "Tasks/c")
	restore()
	settle(tt)
	check("restored", "Goals/g", "Goals/g", "Tasks/c Tasks/a")
	a.renameIn(a.state.ActiveSpace(), "Tasks/c.md")
	a.newName = "c2"
	a.commitRename()
	settle(tt)
	check("renamed", "Goals/g", "Goals/g", "Tasks/c2 Tasks/a")
	for range 2 {
		undo(t, a, tt)
		check("undone", "Goals/g", "", "Tasks/a")
		redo(t, a, tt)
		check("redone", "Goals/g", "Goals/g", "Tasks/c2 Tasks/a")
	}
	undo(t, a, tt)
	if a.doc.dbView.Store.History().CanUndo() {
		t.Error("that a record went is a step")
	}
}

// A task and its goal are both gone, and both come back, in either order.
func TestBothSidesOfARelationComeBack(t *testing.T) {
	for _, rows := range []bool{false, true} {
		for _, taskFirst := range []bool{true, false} {
			t.Run(map[bool]string{true: "rows, ", false: "files, "}[rows]+map[bool]string{true: "task", false: "goal"}[taskFirst]+" first", func(t *testing.T) {
				task, more := "Tasks/a.md", map[string]string{}
				a, tt := twoWaySpace(t, func(tasks, _ *database.Database) {
					if rows {
						task, more["Goals/g.md"] = "r1", rowsOf(tasks)
					}
				}, more)
				a.trashFile = os.Remove
				openAt(t, a, tt, "Tasks.db.md")
				tasks, was := a.doc, linksIn(t, a, "Goals.db.md", "p_back")["g"]
				restores := []func(){remove(t, a, tt, task)}
				if rows {
					restores[0] = func() {
						a.activateDocument(tasks)
						settle(tt)
						undo(t, a, tt)
					}
				}
				a.openSplit(a.state.ActiveSpace(), "Goals.db.md", false, false)
				settle(tt)
				restores = append(restores, remove(t, a, tt, "Goals/g.md"))
				if !taskFirst {
					slices.Reverse(restores)
				}
				for _, restore := range restores {
					restore()
					settle(tt)
				}
				if !a.flush() {
					t.Fatalf("not saved: %q", a.notices)
				}
				if task, goal := linksIn(t, a, "Tasks.db.md", "p_rel")["a"], linksIn(t, a, "Goals.db.md", "p_back")["g"]; task != "Goals/g" || goal != was {
					t.Errorf("the task has %q and the goal %q", task, goal)
				}
			})
		}
	}
}

// linkedAs checks the links of both sides, by the lower-case titles.
func linkedAs(t *testing.T, a *App, when, rel, prop, back string, tasks, goals map[string]string) {
	t.Helper()
	if !a.flush() {
		t.Fatalf("%s: not saved: %q", when, a.notices)
	}
	for _, side := range []struct {
		rel, prop string
		want      map[string]string
	}{{"Tasks.db.md", prop, tasks}, {rel, back, goals}} {
		got := linksIn(t, a, side.rel, side.prop)
		for title, want := range side.want {
			if got[title] != want {
				t.Errorf("%s: %s of %s has %q, not %q", when, title, side.rel, got[title], want)
			}
		}
	}
}

// bothShown has the databases side by side, and returns how to go to each.
func bothShown(t *testing.T, a *App, tt *ui.Tester) (tasks, goals func()) {
	t.Helper()
	var show [2]func()
	openAt(t, a, tt, "Tasks.db.md")
	for i := range show {
		if i == 1 {
			a.openSplit(a.state.ActiveSpace(), "Goals.db.md", false, false)
			settle(tt)
		}
		d := a.doc
		show[i] = func() { a.activateDocument(d); settle(tt) }
	}
	return show[0], show[1]
}

// A step finds its link however that was written, and wherever the record is by
// now that it leads to.
func TestUndoOfALinkThatReadsAnotherWayNow(t *testing.T) {
	for _, link := range []string{"[[Goals/h]]", "[[Goals/h|H]]", "[[Goals/h#Aim]]", "Goals/h.md", "h"} {
		t.Run(link, func(t *testing.T) {
			a, tt := twoWaySpace(t, nil, map[string]string{"Tasks/c.md": "# C\n"})
			openAt(t, a, tt, "Tasks.db.md")
			if _, err := a.ctlDatabaseRecords([]byte(`{"path":"Tasks.db.md","op":"update","record":"Tasks/b.md","fields":{"Goals":["` + link + `"]}}`)); err != nil {
				t.Fatal(err)
			}
			settle(tt)
			want := link
			if strings.HasPrefix(link, "[[") {
				want = "Goals/h"
			}
			linkedAs(t, a, "linked", "Goals.db.md", "p_rel", "p_back", map[string]string{"b": want}, map[string]string{"h": "Tasks/b"})
			relate(t, a, tt, "Tasks/c.md", "p_rel", "Goals/g")
			undo(t, a, tt)
			linkedAs(t, a, "undone", "Goals.db.md", "p_rel", "p_back", map[string]string{"c": ""}, map[string]string{"g": "Tasks/a", "h": "Tasks/b"})
			undo(t, a, tt)
			linkedAs(t, a, "undone twice", "Goals.db.md", "p_rel", "p_back", map[string]string{"b": ""}, map[string]string{"g": "Tasks/a", "h": ""})
		})
	}
	t.Run("moved while the task is gone", func(t *testing.T) {
		a, tt := twoWaySpace(t, func(_, goals *database.Database) { goals.Source.Recursive = true }, map[string]string{"Goals/2026/x.md": "# X\n"})
		a.trashFile = os.Remove
		openAt(t, a, tt, "Tasks.db.md")
		relate(t, a, tt, "Tasks/b.md", "p_rel", "Goals/h")
		restore := remove(t, a, tt, "Tasks/b.md")
		a.moveInto("Goals/h.md", "Goals/2026")
		settle(tt)
		restore()
		settle(tt)
		linkedAs(t, a, "back", "Goals.db.md", "p_rel", "p_back", map[string]string{"b": "Goals/2026/h"}, map[string]string{"h": "Tasks/b"})
		undo(t, a, tt)
		linkedAs(t, a, "undone", "Goals.db.md", "p_rel", "p_back", map[string]string{"b": ""}, map[string]string{"h": ""})
		redo(t, a, tt)
		linkedAs(t, a, "redone", "Goals.db.md", "p_rel", "p_back", map[string]string{"b": "Goals/2026/h"}, map[string]string{"h": "Tasks/b"})
	})
}

// A row that got a goal back which was deleted for a while leaves no link there
// when it goes by redoing its deletion or undoing that it was made.
func TestRowGoesAfterItsGoalIsBack(t *testing.T) {
	for _, made := range []bool{false, true} {
		t.Run(map[bool]string{false: "deleted", true: "made"}[made], func(t *testing.T) {
			more := map[string]string{}
			a, tt := twoWaySpace(t, func(tasks, _ *database.Database) {
				more["Goals/g.md"] = rowsOf(tasks)
				if !made {
					tasks.InlineRows[0].Props["p_rel"] = database.ListValue("Goals/g", "Goals/h")
					more["Goals/h.md"] = "---\nback:\n  - \"[[A]]\"\n---\n\n# H\n"
				}
			}, more)
			a.trashFile = os.Remove
			tasks, goals := bothShown(t, a, tt)
			tasks()
			row, name, was := "r1", "A", ""
			if made {
				row, name, was = create(t, a, tt, "N", map[string]database.Value{"p_rel": database.ListValue("Goals/g")}).ID, "N", "A"
				relate(t, a, tt, row, "p_rel", "Goals/g", "Goals/h")
			}
			goals()
			restore := remove(t, a, tt, "Goals/h.md")
			tasks()
			if !made {
				remove(t, a, tt, row)
			}
			undo(t, a, tt)
			restore()
			settle(tt)
			tasks()
			both := strings.TrimSpace(was + " " + name)
			linkedAs(t, a, "back", "Goals.db.md", "p_rel", "p_back", map[string]string{strings.ToLower(name): "Goals/g Goals/h"}, map[string]string{"g": both, "h": name})
			for range 2 {
				if !made {
					redo(t, a, tt)
				}
				for made && a.doc.dbView.Store.Record(row) != nil {
					undo(t, a, tt)
				}
				linkedAs(t, a, "gone", "Goals.db.md", "p_rel", "p_back", nil, map[string]string{"g": was, "h": ""})
				if made {
					redo(t, a, tt)
				} else {
					undo(t, a, tt)
				}
				linkedAs(t, a, "there again", "Goals.db.md", "p_rel", "p_back", map[string]string{strings.ToLower(name): "Goals/g Goals/h"}, map[string]string{"g": both, "h": name})
			}
		})
	}
}

// chain is a database of tasks that follow each other.
func chain(t *testing.T, limitPrev bool) (*App, *ui.Tester) {
	a, tt := twoWaySpace(t, func(tasks, _ *database.Database) {
		tasks.Properties = append(tasks.Properties,
			database.Property{ID: "p_next", Key: "next", Name: "Next", Type: database.PropRelation, Relation: &database.RelationConfig{TargetDB: "Tasks.db.md", SyncedPropID: "p_prev"}},
			database.Property{ID: "p_prev", Key: "prev", Name: "Previous", Type: database.PropRelation, Relation: &database.RelationConfig{TargetDB: "Tasks.db.md", SyncedPropID: "p_next", LimitOne: limitPrev}})
	}, map[string]string{"Tasks/c.md": "# C\n"})
	a.trashFile = os.Remove
	openAt(t, a, tt, "Tasks.db.md")
	return a, tt
}

// A record that is locked while a step is undone keeps its link. Once it is
// unlocked, redo and undo change it with the others.
func TestUndoOfALinkWhileOneSideIsLocked(t *testing.T) {
	t.Run("goals", func(t *testing.T) {
		a, tt := twoWaySpace(t, func(tasks, _ *database.Database) {
			tasks.Properties[len(tasks.Properties)-1].Relation.LimitOne = true
		}, nil)
		sp := a.state.ActiveSpace()
		openAt(t, a, tt, "Goals.db.md")
		relate(t, a, tt, "Goals/h.md", "p_back", "Tasks/a")
		sp.SetReadOnly("Goals/g.md", true)
		undo(t, a, tt)
		sp.SetReadOnly("Goals/g.md", false)
		redo(t, a, tt)
		linkedAs(t, a, "redone", "Goals.db.md", "p_rel", "p_back", map[string]string{"a": "Goals/h"}, map[string]string{"g": "", "h": "Tasks/a"})
		undo(t, a, tt)
		linkedAs(t, a, "undone", "Goals.db.md", "p_rel", "p_back", map[string]string{"a": "Goals/g"}, map[string]string{"g": "Tasks/a", "h": ""})
	})
	t.Run("tasks", func(t *testing.T) {
		a, tt := chain(t, false)
		sp := a.state.ActiveSpace()
		relate(t, a, tt, "Tasks/a.md", "p_next", "Tasks/b")
		sp.SetReadOnly("Tasks/b.md", true)
		undo(t, a, tt)
		sp.SetReadOnly("Tasks/b.md", false)
		redo(t, a, tt)
		linkedAs(t, a, "redone", "Tasks.db.md", "p_next", "p_prev", map[string]string{"a": "Tasks/b"}, map[string]string{"b": "Tasks/a"})
		undo(t, a, tt)
		linkedAs(t, a, "undone", "Tasks.db.md", "p_next", "p_prev", map[string]string{"a": ""}, map[string]string{"b": ""})
	})
}

// Tasks that had the same next one before the relation got room for one keep it
// when a change of another task is undone.
func TestUndoAfterARelationGotRoomForOne(t *testing.T) {
	a, tt := chain(t, false)
	relate(t, a, tt, "Tasks/a.md", "p_next", "Tasks/c")
	relate(t, a, tt, "Tasks/b.md", "p_next", "Tasks/c")
	st := a.doc.dbView.Store
	prop, _ := st.SchemaSnapshot().PropertyByID("p_prev")
	limited := prop.Clone()
	limited.Relation.LimitOne = true
	affected, err := st.UpdateProperty(limited)
	changed(t, a, tt, affected, err)
	relate(t, a, tt, "Tasks/a.md", "p_next")
	undo(t, a, tt)
	linkedAs(t, a, "undone", "Tasks.db.md", "p_next", "p_prev", map[string]string{"a": "Tasks/c", "b": "Tasks/c"}, map[string]string{"c": "Tasks/a Tasks/b"})
}

// A step of a database related to itself that is undone after a record is back
// changes both sides, also those that the step did not change.
func TestUndoInARelationWithItselfAfterARestore(t *testing.T) {
	t.Run("another task has it", func(t *testing.T) {
		a, tt := chain(t, true)
		relate(t, a, tt, "Tasks/c.md", "p_next", "Tasks/b")
		restore := remove(t, a, tt, "Tasks/c.md")
		relate(t, a, tt, "Tasks/a.md", "p_next", "Tasks/b")
		relate(t, a, tt, "Tasks/a.md", "p_next")
		restore()
		settle(tt)
		linkedAs(t, a, "back", "Tasks.db.md", "p_next", "p_prev", map[string]string{"a": "", "c": "Tasks/b"}, map[string]string{"b": "Tasks/c"})
		for range 2 {
			undo(t, a, tt)
			linkedAs(t, a, "undone", "Tasks.db.md", "p_next", "p_prev", map[string]string{"a": "Tasks/b", "c": ""}, map[string]string{"b": "Tasks/a"})
			redo(t, a, tt)
			linkedAs(t, a, "redone", "Tasks.db.md", "p_next", "p_prev", map[string]string{"a": "", "c": "Tasks/b"}, map[string]string{"b": "Tasks/c"})
		}
	})
	t.Run("the former task was gone", func(t *testing.T) {
		a, tt := chain(t, true)
		relate(t, a, tt, "Tasks/a.md", "p_next", "Tasks/c")
		first := remove(t, a, tt, "Tasks/c.md")
		second := remove(t, a, tt, "Tasks/a.md")
		first()
		settle(tt)
		relate(t, a, tt, "Tasks/c.md", "p_prev", "Tasks/b")
		second()
		settle(tt)
		linkedAs(t, a, "back", "Tasks.db.md", "p_next", "p_prev", map[string]string{"a": "", "b": "Tasks/c"}, map[string]string{"c": "Tasks/b"})
		undo(t, a, tt)
		linkedAs(t, a, "undone", "Tasks.db.md", "p_next", "p_prev", map[string]string{"a": "Tasks/c", "b": ""}, map[string]string{"c": "Tasks/a"})
		redo(t, a, tt)
		linkedAs(t, a, "redone", "Tasks.db.md", "p_next", "p_prev", map[string]string{"a": "", "b": "Tasks/c"}, map[string]string{"c": "Tasks/b"})
	})
}

// The document of a record that cannot be written waits with the link, as any
// document with changes does, and is written once that works.
func TestRecordOfARelationThatCannotBeWritten(t *testing.T) {
	for _, c := range []struct{ name, file, told string }{
		{"own side", "Tasks/b.md", "保存 b 失败"},
		{"other side", "Goals/h.md", "保存 h 失败"},
	} {
		for _, open := range []bool{false, true} {
			t.Run(c.name+map[bool]string{false: "", true: ", both databases open"}[open], func(t *testing.T) {
				a, tt := twoWaySpace(t, nil, nil)
				openAt(t, a, tt, "Tasks.db.md")
				tasks := a.doc
				if open {
					a.openSplit(a.state.ActiveSpace(), "Goals.db.md", false, false)
					settle(tt)
					a.activateDocument(tasks)
					settle(tt)
				}
				writable := unwritable(t, filepath.Join(a.state.ActiveSpace().Root, filepath.FromSlash(c.file)))
				a.notices = nil
				paths, err := a.doc.dbView.Store.SetCell("Tasks/b.md", "p_rel", database.ListValue("Goals/h"))
				if err != nil {
					t.Fatal(err)
				}
				a.databaseOptionsFor(a.doc).OnChanged(paths)
				if len(a.notices) != 1 || !strings.Contains(a.notices[0], c.told) {
					t.Errorf("told %q", a.notices)
				}
				settle(tt)
				if got := a.doc.dbView.Store.Record("Tasks/b.md").Props["p_rel"].List; !slices.Equal(got, []string{"Goals/h"}) {
					t.Errorf("the table shows %q", got)
				}
				if a.closeMain(nil, "linux") {
					t.Error("ArcMD quits without the link")
				}
				a.unsaved = unsavedPrompt{}
				writable()
				if !a.flush() {
					t.Fatalf("not saved: %q", a.notices)
				}
				if task, goal := linksIn(t, a, "Tasks.db.md", "p_rel")["b"], linksIn(t, a, "Goals.db.md", "p_back")["h"]; task != "Goals/h" || goal != "Tasks/b" {
					t.Errorf("the task has %q and the goal %q", task, goal)
				}
			})
		}
	}
}

// When the file of the database on the other side, which is not open, cannot be
// written, the user is told, ArcMD does not quit without the link back, and it
// is written once that works, by saving or by the next change.
func TestOtherSideOfARelationThatCannotBeWritten(t *testing.T) {
	const notSaved = "保存 Goals 失败"
	start := func(t *testing.T) (a *App, tt *ui.Tester, writable func()) {
		a, tt = twoWaySpace(t, goalRows("g", "h"), map[string]string{"Tasks/a.md": "---\ngoals:\n  - \"[[g]]\"\n---\n\n# A\n"})
		openAt(t, a, tt, "Tasks.db.md")
		return a, tt, unwritable(t, filepath.Join(a.state.ActiveSpace().Root, "Goals.db.md"))
	}
	// link returns what the user is told.
	link := func(t *testing.T, a *App, tt *ui.Tester, record string, refs ...string) []string {
		t.Helper()
		settle(tt)
		paths, err := a.doc.dbView.Store.SetCell(record, "p_rel", database.ListValue(refs...))
		if err != nil {
			t.Fatal(err)
		}
		a.databaseOptionsFor(a.doc).OnChanged(paths)
		told := slices.Clone(a.notices)
		settle(tt)
		return told
	}
	check := func(t *testing.T, a *App, g, h string) {
		t.Helper()
		if got := linksIn(t, a, "Goals.db.md", "p_back"); got["g"] != g || got["h"] != h {
			t.Errorf("the goals have the tasks %q", got)
		}
	}
	t.Run("saved later", func(t *testing.T) {
		a, tt, writable := start(t)
		if told := link(t, a, tt, "Tasks/b.md", "h"); len(told) != 1 || !strings.Contains(told[0], notSaved) {
			t.Errorf("told %q", told)
		}
		if a.closeMain(nil, "linux") {
			t.Error("ArcMD quits without the link back")
		}
		a.unsaved = unsavedPrompt{}
		writable()
		if !a.flush() {
			t.Fatalf("not saved: %q", a.notices)
		}
		check(t, a, "Tasks/a", "Tasks/b")
	})
	t.Run("changed again", func(t *testing.T) {
		a, tt, writable := start(t)
		link(t, a, tt, "Tasks/b.md", "h")
		writable()
		if told := link(t, a, tt, "Tasks/a.md", "h"); len(told) > 0 {
			t.Errorf("told %q", told)
		}
		check(t, a, "", "Tasks/b Tasks/a")
	})
	t.Run("changed by another program", func(t *testing.T) {
		a, tt, writable := start(t)
		link(t, a, tt, "Tasks/b.md", "h")
		writable()
		root := a.state.ActiveSpace().Root
		text, err := vault.Read(root, "Goals.db.md")
		if err != nil {
			t.Fatal(err)
		}
		theirs := strings.ReplaceAll(text, `"h"`, `"theirs"`)
		if theirs == text {
			t.Fatal("nothing changed")
		}
		writeSpaceFiles(t, a.state.ActiveSpace(), map[string]string{"Goals.db.md": theirs})
		if a.flush() {
			t.Error("saved over what another program wrote")
		}
		if now, _ := vault.Read(root, "Goals.db.md"); now != theirs {
			t.Errorf("the file is\n%s", now)
		}
	})
	t.Run("cannot be read", func(t *testing.T) {
		a, tt := twoWaySpace(t, goalRows("g", "h"), nil)
		openAt(t, a, tt, "Tasks.db.md")
		writeSpaceFiles(t, a.state.ActiveSpace(), map[string]string{"Goals.db.md": "---\narcmd: database\n---\n\n```arcmd-db\n{\n```\n"})
		if told := link(t, a, tt, "Tasks/b.md", "h"); len(told) != 1 || !strings.Contains(told[0], notSaved) {
			t.Errorf("told %q", told)
		}
	})
}

// A link to a row whose title has signs that end the name in a link leads to
// the row still when the record is read again, and follows the title.
func TestLinksToRowsWithSignsInTheTitle(t *testing.T) {
	for _, title := range []string{"Sprint #1", "C#", "#1", "now | later"} {
		t.Run(title, func(t *testing.T) {
			a, tt := twoWaySpace(t, goalRows("g", title), map[string]string{"Tasks/a.md": "---\ngoals:\n  - \"[[g]]\"\n---\n\n# A\n"})
			openAt(t, a, tt, "Tasks.db.md")
			relate(t, a, tt, "Tasks/b.md", "p_rel", title)
			check := func(when, a1, b string) {
				t.Helper()
				if got := linksIn(t, a, "Tasks.db.md", "p_rel"); got["a"] != a1 || got["b"] != b {
					t.Errorf("%s: the tasks have the goals %q", when, got)
				}
			}
			check("linked", "g", title)
			openAt(t, a, tt, "Goals.db.md")
			retitle(t, a, tt, goalID(2), "plain")
			check("renamed", "g", "plain")
			undo(t, a, tt)
			check("undone", "g", title)
			retitle(t, a, tt, goalID(1), title+"!")
			check("the other one renamed", title+"!", title)
			if got := linksIn(t, a, "Goals.db.md", "p_back"); got[strings.ToLower(title)] != "Tasks/b" || got[strings.ToLower(title)+"!"] != "Tasks/a" {
				t.Errorf("the goals have the tasks %q", got)
			}
		})
	}
}

// Undo brings a link back to a task that may have one goal only since then. The
// goal it had meanwhile loses it, on both sides, and has it again after redo.
func TestUndoOfALinkToWhatHasRoomForOneNow(t *testing.T) {
	for _, rows := range []bool{false, true} {
		t.Run(map[bool]string{false: "files", true: "rows"}[rows], func(t *testing.T) {
			first, second := "Goals/g", "Goals/h"
			var change func(tasks, goals *database.Database)
			more := map[string]string{}
			ids := [2]string{"Goals/g.md", "Goals/h.md"}
			if rows {
				first, second, ids = "g", "h", [2]string{goalID(1), goalID(2)}
				change = goalRows("g", "h")
				more["Tasks/a.md"] = "---\ngoals:\n  - \"[[g]]\"\n---\n\n# A\n"
			}
			a, tt := twoWaySpace(t, change, more)
			openAt(t, a, tt, "Tasks.db.md")
			tasks := a.doc
			a.openSplit(a.state.ActiveSpace(), "Goals.db.md", false, false)
			settle(tt)
			goals := a.doc
			check := func(when, task, g, h string) {
				t.Helper()
				got, back := linksIn(t, a, "Tasks.db.md", "p_rel")["a"], linksIn(t, a, "Goals.db.md", "p_back")
				if got != task || back["g"] != g || back["h"] != h {
					t.Errorf("%s: the task has the goal %q, the goals have %q", when, got, back)
				}
			}
			relate(t, a, tt, ids[1], "p_back", "Tasks/a")
			relate(t, a, tt, ids[1], "p_back")
			check("before", first, "Tasks/a", "")

			a.activateDocument(tasks)
			settle(tt)
			clickOn(t, tt, ui.RoleButton, "属性")
			settle(tt)
			clickOn(t, tt, ui.RoleButton, "配置属性: Goals")
			settle(tt)
			clickOn(t, tt, ui.RoleSwitch, "限制为单条关联")
			settle(tt)
			if prop, _ := tasks.dbView.Store.Database().PropertyByID("p_rel"); !prop.Relation.LimitOne {
				t.Fatal("the task still has room for more")
			}

			a.activateDocument(goals)
			settle(tt)
			undo(t, a, tt)
			check("undone", second, "", "Tasks/a")
			redo(t, a, tt)
			check("done again", first, "Tasks/a", "")
			undo(t, a, tt)
			check("undone again", second, "", "Tasks/a")
			undo(t, a, tt)
			redo(t, a, tt)
			check("the first step done again", second, "", "Tasks/a")
			redo(t, a, tt)
			check("both done again", first, "Tasks/a", "")
		})
	}
}
