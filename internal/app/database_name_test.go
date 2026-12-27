package app

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/dbview"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/egoist/mygo/ui"
)

// recordFiles are the files of the tasks of twoWaySpace.
func recordFiles(t *testing.T, a *App) []string {
	t.Helper()
	var files []string
	for rel := range spaceFiles(t, a.state.ActiveSpace()) {
		if name, ok := strings.CutPrefix(rel, "Tasks/"); ok {
			files = append(files, name)
		}
	}
	slices.Sort(files)
	return files
}

func wantRecordFiles(t *testing.T, a *App, when string, want ...string) {
	t.Helper()
	slices.Sort(want)
	if got := recordFiles(t, a); !slices.Equal(got, want) {
		t.Errorf("%s: the files are %q, not %q", when, got, want)
	}
}

// newRecord makes a record in the table shown, with the title typed over the
// one it comes with.
func newRecord(t *testing.T, tt *ui.Tester, title string) {
	t.Helper()
	if err := tt.Click("+ 新建"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	tt.Type(title)
	tt.Key(0, ui.KeyEnter)
	settle(tt)
}

// The file of a new record gets the name that is typed for the record, so that
// two devices do not give two records one file.
func TestFileOfANewRecordIsNamedForIt(t *testing.T) {
	for _, lang := range []string{"zh-Hans", "zh-Hant", "en"} {
		t.Run(lang, func(t *testing.T) {
			a, tt := twoWaySpace(t, nil, nil)
			defer i18n.SetLanguage("zh-Hans")
			openAt(t, a, tt, "Tasks.db.md")
			i18n.SetLanguage(lang)
			rec := create(t, a, tt, i18n.T("未命名记录"), nil)
			second := create(t, a, tt, i18n.T("未命名记录"), nil)
			wantRecordFiles(t, a, "created", "a.md", "b.md", rec.Title+".md", rec.Title+" 2.md")
			retitle(t, a, tt, second.ID, "Milk")
			retitle(t, a, tt, rec.ID, "Milk")
			wantRecordFiles(t, a, "named", "a.md", "b.md", "Milk.md", "Milk 2.md")
		})
	}
}

// What the table does goes on with the record under its new name.
func TestNamingANewRecordInTheTable(t *testing.T) {
	a, tt := twoWaySpace(t, nil, nil)
	openAt(t, a, tt, "Tasks.db.md")
	newRecord(t, tt, "Milk")
	wantRecordFiles(t, a, "named", "a.md", "b.md", "Milk.md")
	st := a.doc.dbView
	if st.FocusRecordID != "Tasks/Milk.md" || !st.TableHandle.Focused() {
		t.Errorf("the table is at %q, focused: %v", st.FocusRecordID, st.TableHandle.Focused())
	}
	if rows := st.Store.Query(st.ActiveViewID(), database.QueryOptions{}).Rows; len(rows) != 3 || rows[2].ID != "Tasks/Milk.md" {
		t.Errorf("the record is not the last one: %v", rows)
	}
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if st.FocusRow != 2 || st.FocusCol != 1 {
		t.Errorf("Right went to %d, %d", st.FocusRow, st.FocusCol)
	}

	relate(t, a, tt, "Tasks/Milk.md", "p_rel", "Goals/h")
	if got := linksIn(t, a, "Goals.db.md", "p_back"); got["h"] != "Tasks/Milk" {
		t.Errorf("the goals have %q", got)
	}
	undo(t, a, tt)
	undo(t, a, tt)
	if rec := st.Store.Record("Tasks/Milk.md"); rec == nil || rec.Title != "未命名记录" {
		t.Errorf("undone, the record is %v", rec)
	}
	redo(t, a, tt)
	redo(t, a, tt)
	if got := linksIn(t, a, "Goals.db.md", "p_back"); got["h"] != "Tasks/Milk" {
		t.Errorf("done again, the goals have %q", got)
	}
	wantRecordFiles(t, a, "done again", "a.md", "b.md", "Milk.md")
}

// A relation from before the record had a name leads to it.
func TestLinksFollowTheNameOfANewRecord(t *testing.T) {
	a, tt := twoWaySpace(t, nil, map[string]string{"Note.md": "# Note\n\nSee [[未命名记录]].\n"})
	openAt(t, a, tt, "Tasks.db.md")
	rec := create(t, a, tt, "未命名记录", map[string]database.Value{"p_rel": database.ListValue("Goals/g")})
	a.doc.dbView.SelectedIDs[rec.ID] = true
	retitle(t, a, tt, rec.ID, "Milk")
	if got := linksIn(t, a, "Goals.db.md", "p_back"); got["g"] != "Tasks/a Tasks/Milk" {
		t.Errorf("the goals have %q", got)
	}
	if got := linksIn(t, a, "Tasks.db.md", "p_rel"); got["milk"] != "Goals/g" {
		t.Errorf("the tasks have %q", got)
	}
	if !a.doc.dbView.SelectedIDs["Tasks/Milk.md"] || a.doc.dbView.SelectedIDs["Tasks/未命名记录.md"] {
		t.Errorf("selected: %v", a.doc.dbView.SelectedIDs)
	}
	inFile(t, a, "Note.md", "See [[Milk]].")
}

// A page that shows the database can take back what was done there before the
// record had a name.
func TestNamingANewRecordOnAPage(t *testing.T) {
	a, tt := twoWaySpace(t, nil, map[string]string{"Page.md": "# Page\n" + databaseEmbed("Tasks.db.md")})
	openAt(t, a, tt, "Page.md")
	store := func() (*database.Store, dbview.Options) {
		st, opts, _, err := a.loadDatabaseFor(a.doc, "Tasks.db.md")
		if err != nil {
			t.Fatal(err)
		}
		return st, opts
	}
	st, opts := store()
	rec, err := st.CreateRecord("未命名记录", map[string]database.Value{"p_rel": database.ListValue("Goals/g")}, "")
	if err != nil {
		t.Fatal(err)
	}
	opts.OnAfterCreate(rec)
	opts.OnChanged([]string{rec.Path})
	settle(tt)
	views := a.doc.ed.DatabaseViews()
	if len(views) != 1 {
		t.Fatalf("the page has %d views", len(views))
	}
	views[0].SelectedIDs[rec.ID] = true
	step := func(change func(st *database.Store) ([]string, error)) {
		t.Helper()
		st, opts := store()
		affected, err := change(st)
		if err != nil {
			t.Fatal(err)
		}
		opts.OnChanged(affected)
		settle(tt)
		if !a.flush() {
			t.Fatalf("not saved: %q", a.notices)
		}
	}
	step(func(st *database.Store) ([]string, error) {
		return st.SetCell(rec.ID, "prop_title", database.TextValue("Milk"))
	})
	wantRecordFiles(t, a, "named", "a.md", "b.md", "Milk.md")
	if now, _ := store(); now != st || !views[0].SelectedIDs["Tasks/Milk.md"] {
		t.Errorf("the page has another store: %v, selected: %v", now != st, views[0].SelectedIDs)
	}
	if got := linksIn(t, a, "Goals.db.md", "p_back"); got["g"] != "Tasks/a Tasks/Milk" {
		t.Errorf("the goals have %q", got)
	}
	step(func(st *database.Store) ([]string, error) { affected, _ := st.Undo(); return affected, nil })
	inFile(t, a, "Tasks/Milk.md", "# 未命名记录")
	step(func(st *database.Store) ([]string, error) { affected, _ := st.Redo(); return affected, nil })
	inFile(t, a, "Tasks/Milk.md", "# Milk")
	if rec := st.Record("Tasks/Milk.md"); rec == nil || rec.Title != "Milk" {
		t.Errorf("done again, the record is %v", rec)
	}
}

// The name waits while something else is written in the table.
func TestNameOfANewRecordWaitsForTheTable(t *testing.T) {
	a, tt := twoWaySpace(t, nil, nil)
	openAt(t, a, tt, "Tasks.db.md")
	rec := create(t, a, tt, "未命名记录", nil)
	st := a.doc.dbView
	affected, err := st.Store.SetCell(rec.ID, "prop_title", database.TextValue("Milk"))
	if err != nil {
		t.Fatal(err)
	}
	st.StartEditCell("Tasks/b.md", "prop_title", "B")
	a.databaseOptionsFor(a.doc).OnChanged(affected)
	settle(tt)
	wantRecordFiles(t, a, "writing", "a.md", "b.md", "未命名记录.md")
	st.CancelEdit()
	tt.Advance(2 * time.Second)
	settle(tt)
	wantRecordFiles(t, a, "written", "a.md", "b.md", "Milk.md")
}

// A title written in the page of a new record, or beside the table, names the
// file as well, and goes on to until the page is closed.
func TestTitleInThePageOfANewRecord(t *testing.T) {
	for name, peek := range map[string]bool{"page": false, "panel": true} {
		t.Run(name, func(t *testing.T) {
			a, tt := twoWaySpace(t, nil, map[string]string{"Tasks/未命名记录.md": "# 未命名记录\n"})
			openAt(t, a, tt, "Tasks.db.md")
			d := a.doc
			if peek {
				st := d.dbView.Store
				a.openRecordPeek(d, st, d.space, st.Record("Tasks/未命名记录.md"), dbview.OpenSidePeek)
				settle(tt)
				d = a.dbPeek.doc
			} else {
				openAt(t, a, tt, "Tasks/未命名记录.md")
				d = a.doc
			}
			for _, title := range []string{"Mi", "Milk"} {
				d.enterTitle(title)
				tt.Advance(3 * time.Second)
				settle(tt)
				if d.rel != "Tasks/"+title+".md" {
					t.Errorf("the page %q is at %s", title, d.rel)
				}
				wantRecordFiles(t, a, title, "a.md", "b.md", title+".md")
			}
			if peek && (!a.dbPeek.open || a.dbPeek.doc != d || a.dbPeek.recordID != "Tasks/Milk.md") {
				t.Errorf("the panel shows %q", a.dbPeek.recordID)
			}
		})
	}
}

// Two devices that each make a record and name it have two records once they
// come together, though both files began with the same name.
func TestTwoDevicesEachMakeARecord(t *testing.T) {
	add := func(title string) func(root string) {
		return func(root string) {
			t.Helper()
			a, tt := newTestApp(t)
			a.state.ActiveSpace().Root = root
			a.refreshTree()
			openAt(t, a, tt, docDemoTasks)
			rec := create(t, a, tt, "未命名记录", map[string]database.Value{"prop_status": database.TextValue("未开始")})
			retitle(t, a, tt, rec.ID, title)
		}
	}
	d := newDatabaseDemo(t, add("订会议室"), add("写周报"))
	d.settledTasks("回归测试 未开始，灰度名单 未开始，官网文案 未开始，订会议室 未开始，写周报 未开始")
}

// Other records keep their names, and looking at one names no file.
func TestRecordsThatKeepTheirFile(t *testing.T) {
	a, tt := twoWaySpace(t, nil, map[string]string{
		"Tasks/未命名记录.md": "# Milk\n",
		"Goals/未命名记录.md": "# Bread\n",
		"未命名记录.md":       "# Page\n",
	})
	openAt(t, a, tt, "Tasks.db.md")
	retitle(t, a, tt, "Tasks/a.md", "Bread")
	openAt(t, a, tt, "Tasks/未命名记录.md")
	tt.Advance(3 * time.Second)
	settle(tt)
	wantRecordFiles(t, a, "opened", "a.md", "b.md", "未命名记录.md")
	openAt(t, a, tt, "Goals.db.md")
	a.state.ActiveSpace().SetReadOnly("Goals/未命名记录.md", true)
	a.nameRecords(a.state.ActiveSpace(), a.doc.dbView.Store, []string{"Goals/未命名记录.md"})
	a.modelChanged()
	settle(tt)
	if _, ok := spaceFiles(t, a.state.ActiveSpace())["Goals/未命名记录.md"]; !ok {
		t.Error("a locked record got another name")
	}
	openAt(t, a, tt, "未命名记录.md")
	a.doc.enterTitle("Letter")
	tt.Advance(3 * time.Second)
	settle(tt)
	if a.doc.rel != "未命名记录.md" {
		t.Errorf("a page that is no record went to %s", a.doc.rel)
	}
}
