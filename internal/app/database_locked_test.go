package app

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/dbview"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/egoist/mygo/ui"
)

const (
	lockedTask  = "---\nstatus: 未开始\ndone: false\nscore: 42\ndate: 2026-11-12\n---\n\n# Alpha\n\nText.\n"
	otherTask   = "---\nstatus: 未开始\ndone: false\nscore: 7\ndate: 2026-11-12\n---\n\n# Beta\n\nText.\n"
	alphaLocked = "「Alpha」已锁定，解锁后才能修改。"
)

// lockedRecord is a database, shown in view, whose record Alpha is locked. In
// a split, Alpha is open as well.
func lockedRecord(t *testing.T, view database.ViewType, split bool) (*App, *ui.Tester, *database.Store) {
	t.Helper()
	a, tt := newTestApp(t)
	tt.Resize(2400, 900)
	sp := a.state.ActiveSpace()
	db, dbRel := seedAppDatabase(t, a, "Tasks")
	if view != database.ViewTable {
		vc := dbview.NewViewConfig(view, string(view), db)
		db.Views, db.ActiveView = append(db.Views, vc), vc.ID
		writeSpaceFiles(t, sp, map[string]string{dbRel: encodedDatabase(t, "", db)})
	}
	writeSpaceFiles(t, sp, map[string]string{"Tasks/a.md": lockedTask, "Tasks/b.md": otherTask})
	sp.SetReadOnly("Tasks/a.md", true)
	a.refreshTree()
	a.open(dbRel)
	settle(tt)
	store := a.doc.dbView.Store
	if split {
		a.openSplit(sp, "Tasks/a.md", false, false)
		settle(tt)
		if d := a.residentDocument(sp.ID, "Tasks/a.md"); d == nil || !d.ed.ReadOnly {
			t.Fatal("Alpha is not open and locked")
		}
	}
	return a, tt, store
}

// inRow is where the row of a record shows an element that is called name.
func inRow(t *testing.T, tt *ui.Tester, record, name string) ui.Point {
	t.Helper()
	row, ok := tt.Find(record)
	if !ok {
		t.Fatalf("no row of %s in %v", record, tt.Texts())
	}
	for _, el := range tt.AccessAll() {
		if el.Name == name && !el.Offscreen && el.Bounds.X > row.X && el.Bounds.Y < row.Y+row.H && el.Bounds.Y+el.Bounds.H > row.Y {
			return el.Bounds.Center()
		}
	}
	t.Fatalf("no %s in the row of %s", name, record)
	return ui.Point{}
}

// A record whose document is locked keeps its values in every view of the
// database, whether the document is open or not, and the reason is told.
func TestLockedRecordKeepsItsValues(t *testing.T) {
	type try struct {
		name string
		view database.ViewType
		told string
		do   func(t *testing.T, a *App, tt *ui.Tester, store *database.Store)
		beta string // what the document of the other record says after it
	}
	click := func(name string) func(*testing.T, *App, *ui.Tester, *database.Store) {
		return func(t *testing.T, a *App, tt *ui.Tester, _ *database.Store) {
			tt.ClickAt(inRow(t, tt, "Alpha", name))
			settle(tt)
		}
	}
	for _, try := range []try{
		{name: "option", do: func(t *testing.T, a *App, tt *ui.Tester, store *database.Store) {
			click("未开始")(t, a, tt, store)
			if tt.HasText("选项搜索") {
				t.Error("the options are shown")
				if err := tt.Click("进行中"); err != nil {
					t.Fatal(err)
				}
			}
		}},
		{name: "text", do: func(t *testing.T, a *App, tt *ui.Tester, store *database.Store) {
			click("42")(t, a, tt, store)
			tt.Type("7")
			tt.Key(0, ui.KeyEnter)
		}},
		{name: "check", do: func(t *testing.T, a *App, tt *ui.Tester, store *database.Store) {
			click("完成")(t, a, tt, store)
			at := inRow(t, tt, "Alpha", "完成")
			for _, el := range tt.AccessAll() {
				if el.Role == ui.RoleCheckBox && el.Checked && el.Bounds.Contains(at) {
					t.Error("the box is checked")
				}
			}
		}},
		{name: "keys", do: func(t *testing.T, a *App, tt *ui.Tester, store *database.Store) {
			tt.ClickAt(inRow(t, tt, "Beta", "7"))
			tt.Frame()
			tt.Key(0, ui.KeyEscape)
			tt.Key(0, ui.KeyUp)
			tt.Frame()
			tt.Type("99")
			tt.Key(0, ui.KeyEnter)
		}},
		{name: "some of the selected", beta: strings.Replace(otherTask, "未开始", "已完成", 1), do: func(t *testing.T, a *App, tt *ui.Tester, store *database.Store) {
			for _, name := range []string{"全选", "设置状态", "已完成"} {
				if err := tt.Click(name); err != nil {
					t.Fatal(err)
				}
				settle(tt)
			}
		}},
		{name: "card", view: database.ViewBoard, do: func(t *testing.T, a *App, tt *ui.Tester, store *database.Store) {
			card, ok := tt.Find("Alpha")
			column, there := tt.Find("进行中")
			if !ok || !there {
				t.Fatalf("no board in %v", tt.Texts())
			}
			from, to := card.Center(), ui.Point{X: column.Center().X, Y: card.Center().Y}
			tt.Press(from, 0)
			for i := range 10 {
				tt.MoveTo(ui.Point{X: from.X + (to.X-from.X)*float32(i+1)/10, Y: from.Y + float32(i)})
				tt.Frame()
			}
			tt.Release(to)
		}},
		{name: "undo", do: func(t *testing.T, a *App, tt *ui.Tester, store *database.Store) {
			sp := a.state.ActiveSpace()
			lock := func(on bool) {
				sp.SetReadOnly("Tasks/a.md", on)
				if d := a.residentDocument(sp.ID, "Tasks/a.md"); d != nil {
					d.ed.SetReadOnly(on)
				}
			}
			set := func(value string) {
				affected, err := store.SetCell("Tasks/a.md", "prop_status", database.TextValue(value))
				if err != nil {
					t.Fatal(err)
				}
				a.syncDatabaseEditsToDocs(sp, a.residentDocument(sp.ID, "Tasks.db.md"), store, affected)
			}
			lock(false)
			set("进行中")
			set("未开始")
			lock(true)
			settle(tt)
			tt.ClickAt(inRow(t, tt, "Beta", "7"))
			tt.Frame()
			tt.Key(0, ui.KeyEscape)
			tt.Key(ui.Cmd, ui.KeyZ)
			settle(tt)
		}},
		{name: "event", view: database.ViewCalendar, do: func(t *testing.T, a *App, tt *ui.Tester, store *database.Store) {
			a.doc.dbView.CalendarCursor.Set(time.Date(2026, 11, 12, 0, 0, 0, 0, time.Local))
			settle(tt)
			if err := tt.Click("Alpha"); err != nil {
				t.Fatal(err)
			}
			settle(tt)
			for _, el := range tt.AccessAll() {
				if el.Name == "事件标题" && el.Role == ui.RoleTextField {
					t.Error("the title can be edited")
				}
			}
			if err := tt.Click("开始时间"); err != nil {
				t.Fatal(err)
			}
			settle(tt)
			if tt.Click("cdp-day:2026-11-20") == nil {
				tt.Frame()
				if err := tt.Click("确定"); err != nil {
					t.Fatal(err)
				}
			}
		}},
	} {
		for _, split := range []bool{false, true} {
			name := try.name
			if split {
				name += " in a split"
			}
			t.Run(name, func(t *testing.T) {
				view := try.view
				if view == "" {
					view = database.ViewTable
				}
				a, tt, store := lockedRecord(t, view, split)
				sp := a.state.ActiveSpace()
				if split {
					a.openSplit(sp, "Tasks.db.md", false, false)
					settle(tt)
				}
				try.do(t, a, tt, store)
				settle(tt)
				if !tt.HasText(alphaLocked) {
					t.Errorf("the reason is missing in %v", tt.Texts())
				}
				if !a.flush() {
					t.Fatalf("not saved: %v", a.notices)
				}
				settle(tt)
				beta := try.beta
				if beta == "" {
					beta = otherTask
				}
				for rel, want := range map[string]string{"Tasks/a.md": lockedTask, "Tasks/b.md": beta} {
					if got, err := vault.Read(sp.Root, rel); err != nil || got != want {
						t.Errorf("%s: %q, %v", rel, got, err)
					}
				}
				rec := store.RecordByPath("Tasks/a.md")
				if rec == nil || rec.Title != "Alpha" || rec.Props["prop_status"].Text != "未开始" || rec.Props["prop_done"].Bool || rec.Props["prop_score"].Number != 42 || rec.Props["prop_date"].Date.Start != "2026-11-12" {
					t.Errorf("the table shows %+v", rec)
				}
			})
		}
	}
}

// The header of a locked page and the preview of a locked record do not open
// what could not be saved.
func TestLockedRecordHasNoFieldsToEdit(t *testing.T) {
	for _, where := range []string{"preview", "page"} {
		t.Run(where, func(t *testing.T) {
			a, tt, store := lockedRecord(t, database.ViewTable, false)
			sp := a.state.ActiveSpace()
			if where == "preview" {
				a.openRecordPeek(a.doc, store, sp, store.RecordByPath("Tasks/a.md"), dbview.OpenSidePeek)
				settle(tt)
				header, _ := tt.Find("页面属性")
				var title ui.Rect // the one right above the properties
				for _, el := range tt.AccessAll() {
					if el.Name == "Alpha" && el.Bounds.X > header.X && el.Bounds.Y < header.Y && el.Bounds.Y > title.Y {
						title = el.Bounds
					}
				}
				tt.ClickAt(title.Center())
				settle(tt)
				if a.dbPeek.editingTitle {
					t.Error("the title is edited")
					tt.Type("Other")
					tt.Key(0, ui.KeyEnter)
				}
				if !tt.HasText(alphaLocked) {
					t.Errorf("no reason for the title in %v", tt.Texts())
				}
				tt.Advance(10 * time.Second)
				tt.Frame()
			} else {
				a.open("Tasks/a.md")
				settle(tt)
				if err := tt.Click("页面属性"); err != nil {
					t.Fatal(err)
				}
			}
			settle(tt)
			for _, value := range []string{"未开始", "2026-11-12", "完成", "42"} {
				header, ok := tt.Find("页面属性")
				if !ok || tt.HasText(alphaLocked) {
					t.Fatalf("header %v in %v", ok, tt.Texts())
				}
				field := func() (found ui.AccessInfo) {
					for _, el := range tt.AccessAll() {
						if el.Name == value && !el.Offscreen && el.Bounds.X > header.X+100 && el.Bounds.Y > header.Y && found.Name == "" {
							found = el
						}
					}
					return found
				}
				at := field().Bounds.Center()
				tt.ClickAt(at)
				settle(tt)
				if tt.HasText("选项搜索") || tt.HasText("今天") || field().Checked || !tt.HasText(alphaLocked) {
					t.Errorf("%s: a field that is open, a change or no reason in %v", value, tt.Texts())
				}
				tt.Advance(10 * time.Second)
				tt.Frame()
			}
			if !a.flush() {
				t.Fatalf("not saved: %v", a.notices)
			}
			if got, _ := vault.Read(sp.Root, "Tasks/a.md"); got != lockedTask {
				t.Errorf("the locked document is %q", got)
			}
		})
	}
}

// A link between two databases is written on the side that can change.
func TestLockedRecordKeepsItsSideOfARelation(t *testing.T) {
	for _, where := range []string{"closed", "in a split", "same database"} {
		t.Run(where, func(t *testing.T) {
			a, tt := newTestApp(t)
			sp := a.state.ActiveSpace()
			tasks := database.NewDefault("Tasks", database.SourceConfig{Type: database.SourceFolder})
			goals := database.NewDefault("Goals", database.SourceConfig{Type: database.SourceFolder})
			target, goal := "Goals.db.md", "Goals/g.md"
			back := database.Property{ID: "p_tasks", Key: "tasks", Name: "Tasks", Type: database.PropRelation, Relation: &database.RelationConfig{TargetDB: "Tasks.db.md", SyncedPropID: "p_goals"}}
			if where == "same database" {
				target, goal = "Tasks.db.md", "Tasks/g.md"
				tasks.Properties = append(tasks.Properties, back)
			} else {
				goals.Properties = append(goals.Properties, back)
			}
			tasks.Properties = append(tasks.Properties, database.Property{ID: "p_goals", Key: "goals", Name: "Goals", Type: database.PropRelation, Relation: &database.RelationConfig{TargetDB: target, SyncedPropID: "p_tasks"}})
			const text = "---\nstatus: 未开始\n---\n\n# Alpha\n"
			writeSpaceFiles(t, sp, map[string]string{
				"Tasks.db.md": encodedDatabase(t, "", tasks),
				"Goals.db.md": encodedDatabase(t, "", goals),
				"Tasks/t.md":  "# Task\n",
				goal:          text,
			})
			sp.SetReadOnly(goal, true)
			a.refreshTree()
			a.open("Tasks.db.md")
			tt.Frame()
			db := a.doc
			if where == "in a split" {
				a.openSplit(sp, "Goals.db.md", false, false)
				a.openSplit(sp, goal, false, false)
			}
			settle(tt)

			affected, err := db.dbView.Store.SetCell("Tasks/t.md", "p_goals", database.ListValue("[["+strings.TrimSuffix(goal, ".md")+"]]"))
			if err != nil {
				t.Fatal(err)
			}
			a.syncDatabaseEditsToDocs(sp, db, db.dbView.Store, affected)
			settle(tt)
			if !tt.HasText(alphaLocked) {
				t.Errorf("the reason is missing in %v", tt.Texts())
			}
			if !a.flush() {
				t.Fatalf("not saved: %v", a.notices)
			}
			if got, _ := vault.Read(sp.Root, "Tasks/t.md"); !strings.Contains(got, "[["+strings.TrimSuffix(goal, ".md")+"]]") {
				t.Errorf("the task is %q", got)
			}
			if got, _ := vault.Read(sp.Root, goal); got != text {
				t.Errorf("the locked goal is %q", got)
			}
			if d := a.residentDocument(sp.ID, "Goals.db.md"); d != nil {
				if rec := d.dbView.Store.RecordByPath(goal); rec == nil || len(rec.Props["p_tasks"].List) > 0 {
					t.Errorf("the other table shows %+v", rec)
				}
			}
		})
	}
}

// The properties of a database change without its locked documents, which the
// table goes on to show as they are.
func TestLockedRecordStaysWhenPropertiesChange(t *testing.T) {
	for _, split := range []bool{false, true} {
		a, tt, store := lockedRecord(t, database.ViewTable, split)
		sp := a.state.ActiveSpace()
		db := a.residentDocument(sp.ID, "Tasks.db.md")
		var done, score database.Property
		for _, p := range store.Database().Properties {
			switch p.ID {
			case "prop_done":
				done = p
			case "prop_score":
				score = p
			}
		}
		done.Type = database.PropDate
		score.Type = database.PropText
		sync := func(affected []string, err error) {
			t.Helper()
			if err != nil {
				t.Fatal(err)
			}
			a.syncDatabaseEditsToDocs(sp, db, store, affected)
			settle(tt)
			if !a.flush() {
				t.Fatalf("not saved: %v", a.notices)
			}
			if got, _ := vault.Read(sp.Root, "Tasks/a.md"); got != lockedTask {
				t.Fatalf("the locked document is %q", got)
			}
		}
		undo := func() {
			t.Helper()
			affected, ok := store.Undo()
			if !ok {
				t.Fatal("nothing to undo")
			}
			sync(affected, nil)
		}
		sync(store.UpdateProperty(done)) // which has no value for false
		if got, _ := vault.Read(sp.Root, "Tasks/b.md"); strings.Contains(got, "done:") {
			t.Fatalf("the other document is %q", got)
		}
		undo()
		sync(store.UpdateProperty(score))
		if rec := store.RecordByPath("Tasks/a.md"); rec.Props["prop_score"].PlainString() != "42" {
			t.Errorf("the table shows %+v", rec)
		}
		undo()
		sync(store.DeleteProperty("prop_score"))
		undo()
		if rec := store.RecordByPath("Tasks/a.md"); rec == nil || rec.Props["prop_score"].Number != 42 || rec.Props["prop_done"].Kind != database.ValBool {
			t.Errorf("the table shows %+v", rec)
		}
		if tt.HasText(alphaLocked) {
			t.Error("nobody asked for a change of the document")
		}
	}
}

// A command that changes a locked record says so and changes nothing.
func TestControlKeepsALockedRecord(t *testing.T) {
	for _, split := range []bool{false, true} {
		a, _, _ := lockedRecord(t, database.ViewTable, split)
		sp := a.state.ActiveSpace()
		body := "New text.\n"
		for _, change := range []map[string]any{{"fields": map[string]any{"状态": "已完成"}}, {"title": "Other"}, {"body": body}} {
			change["path"], change["op"], change["record"] = "Tasks.db.md", "update", "Alpha"
			raw, err := json.Marshal(change)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := a.ctlDatabaseRecords(raw); err == nil || !strings.Contains(err.Error(), "locked") {
				t.Errorf("%s: %v", raw, err)
			}
		}
		if !a.flush() {
			t.Fatalf("not saved: %v", a.notices)
		}
		if got, _ := vault.Read(sp.Root, "Tasks/a.md"); got != lockedTask {
			t.Errorf("the locked document is %q", got)
		}
	}
}
