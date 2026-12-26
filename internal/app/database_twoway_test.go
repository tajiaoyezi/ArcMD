package app

import (
	"strings"
	"testing"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/editor"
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
