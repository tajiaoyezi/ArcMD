package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/dbview"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/egoist/mygo/ui"
)

// peekWithText opens a database with the records first and second, and writes
// into the first one in the panel.
func peekWithText(t *testing.T, a *App, tt *ui.Tester, mode string) *document {
	t.Helper()
	tt.Resize(1240, 800)
	sp := a.state.ActiveSpace()
	_, dbRel := seedAppDatabase(t, a, "Tasks")
	writeSpaceFiles(t, sp, map[string]string{
		"Tasks/first.md":  "# First\n\nBody one.\n",
		"Tasks/second.md": "# Second\n\nBody two.\n",
	})
	a.refreshTree()
	a.open(dbRel)
	settle(tt)
	peekAt(a, "Tasks/first.md", mode)
	settle(tt)
	d := a.dbPeek.doc
	if d == nil {
		t.Fatal("the panel does not show the record")
	}
	d.ed.SetSelection(d.ed.Len(), d.ed.Len())
	d.ed.Focus()
	tt.Frame()
	tt.Type(" written in the panel")
	tt.Frame()
	if !strings.Contains(d.text(), "written in the panel") {
		t.Fatalf("not typed: %q", d.text())
	}
	return d
}

func peekAt(a *App, rel, mode string) {
	store := a.doc.dbView.Store
	a.openRecordPeek(a.doc, store, a.doc.space, store.RecordByPath(rel), mode)
}

func hasPanelText(t *testing.T, a *App) bool {
	t.Helper()
	text, err := vault.Read(root(a), "Tasks/first.md")
	if err != nil {
		t.Fatal(err)
	}
	return strings.Contains(text, "written in the panel")
}

// Without autosave the panel of a record asks about what was written there
// before it shows something else, as a page does.
func TestLeavingTheRecordPanelWithEdits(t *testing.T) {
	for how, c := range map[string]struct {
		mode  string
		leave func(t *testing.T, a *App, tt *ui.Tester)
		left  func(a *App) bool
	}{
		"close": {dbview.OpenSidePeek, func(t *testing.T, a *App, tt *ui.Tester) {
			if err := tt.Click("关闭预览"); err != nil {
				t.Fatal(err)
			}
		}, func(a *App) bool { return !a.dbPeek.open && a.doc.isDatabase() }},
		"click outside": {dbview.OpenCenterPeek, func(t *testing.T, a *App, tt *ui.Tester) { tt.ClickAt(ui.Point{X: 40, Y: 500}) },
			func(a *App) bool { return !a.dbPeek.open && a.doc.isDatabase() }},
		"another row": {dbview.OpenSidePeek, func(t *testing.T, a *App, tt *ui.Tester) { peekAt(a, "Tasks/second.md", dbview.OpenSidePeek) },
			func(a *App) bool { return a.dbPeek.doc != nil && a.dbPeek.doc.rel == "Tasks/second.md" }},
		"another row as a page": {dbview.OpenSidePeek, func(t *testing.T, a *App, tt *ui.Tester) { peekAt(a, "Tasks/second.md", dbview.OpenFullPage) },
			func(a *App) bool { return !a.dbPeek.open && a.doc.rel == "Tasks/second.md" }},
		"another document": {dbview.OpenSidePeek, func(t *testing.T, a *App, tt *ui.Tester) { a.open("Welcome.md") },
			func(a *App) bool { return !a.dbPeek.open && a.doc.rel == "Welcome.md" }},
		"back": {dbview.OpenSidePeek, func(t *testing.T, a *App, tt *ui.Tester) { a.goHistory(-1) },
			func(a *App) bool { return !a.dbPeek.open && a.doc.rel == "Welcome.md" }},
		"close pane": {dbview.OpenSidePeek, func(t *testing.T, a *App, tt *ui.Tester) {
			a.openSplit(a.state.ActiveSpace(), "Welcome.md", false, false)
			settle(tt)
			a.closePane(0)
		}, func(a *App) bool { return !a.dbPeek.open && a.doc.rel == "Welcome.md" }},
	} {
		for _, answer := range []string{"取消", "保存", "不保存"} {
			t.Run(how+" "+answer, func(t *testing.T) {
				a, tt := newTestApp(t)
				a.prefs.NoAutosave = true
				d := peekWithText(t, a, tt, c.mode)
				c.leave(t, a, tt)
				settle(tt)
				if !a.unsaved.open || a.dbPeek.doc != d {
					t.Fatalf("nothing is asked about the text; it is saved: %v, open: %v", hasPanelText(t, a), a.isResidentDocument(d))
				}
				if err := tt.Click(answer); err != nil {
					t.Fatal(err)
				}
				settle(tt)
				if answer == "取消" {
					if a.dbPeek.doc != d || !d.hasUnsavedChanges() || hasPanelText(t, a) {
						t.Fatal("the panel does not stay as it was")
					}
					return
				}
				if !c.left(a) {
					t.Fatalf("shown is %s, the panel is open: %v", a.doc.rel, a.dbPeek.open)
				}
				if saved := hasPanelText(t, a); saved != (answer == "保存") {
					t.Fatalf("saved: %v", saved)
				}
				if a.residentDocument(a.state.ActiveSpace().ID, "Tasks/first.md") != nil {
					t.Fatal("the record is still open")
				}
			})
		}
	}
}

// Nothing is asked where the text stays open: the page takes over the document
// of the panel, and a pinned document stays in memory.
func TestTheTextOfTheRecordPanelGoesAlong(t *testing.T) {
	for how, open := range map[string]func(t *testing.T, a *App, tt *ui.Tester){
		"button": func(t *testing.T, a *App, tt *ui.Tester) {
			if err := tt.Click("打开为整页"); err != nil {
				t.Fatal(err)
			}
		},
		"sidebar": func(t *testing.T, a *App, tt *ui.Tester) { a.open("Tasks/first.md") },
		"pinned": func(t *testing.T, a *App, tt *ui.Tester) {
			a.togglePin(a.state.ActiveSpace(), "Tasks/first.md")
			if err := tt.Click("关闭预览"); err != nil {
				t.Fatal(err)
			}
			settle(tt)
			if a.dbPeek.open {
				t.Fatal("the panel is still open")
			}
			a.open("Tasks/first.md")
		},
	} {
		t.Run(how, func(t *testing.T) {
			a, tt := newTestApp(t)
			a.prefs.NoAutosave = true
			d := peekWithText(t, a, tt, dbview.OpenSidePeek)
			open(t, a, tt)
			settle(tt)
			if a.unsaved.open || a.dbPeek.open || a.doc != d || !d.hasUnsavedChanges() {
				t.Fatalf("asked: %v, panel: %v, shown is %s with %q", a.unsaved.open, a.dbPeek.open, a.doc.rel, a.doc.text())
			}
		})
	}
}

// Without autosave, closing the window asks about the panel, too: the main
// window, and that of a database.
func TestClosingAWindowWithARecordPanel(t *testing.T) {
	t.Run("main", func(t *testing.T) {
		a, tt := newTestApp(t)
		a.prefs.NoAutosave = true
		a.quitting = true
		d := peekWithText(t, a, tt, dbview.OpenSidePeek)
		if a.closeMain(&fakeMainWindow{}, "windows") || !a.unsaved.open || a.unsaved.docs[0] != d {
			t.Fatal("nothing is asked about the text")
		}
	})
	t.Run("database", func(t *testing.T) {
		a, tt := newTestApp(t)
		var win *fakeWindow
		a.newWindow = func(title string, view func(), close func() bool) windowHandle {
			win = &fakeWindow{title: title, view: view, close: close}
			return win
		}
		a.prefs.NoAutosave = true
		sp := a.state.ActiveSpace()
		_, dbRel := seedAppDatabase(t, a, "Tasks")
		writeSpaceFiles(t, sp, map[string]string{"Tasks/first.md": "# First\n\nBody one.\n"})
		a.openInWindow(sp, dbRel)
		wt := ui.NewTester(win.view, 1240, 800)
		settle(wt)
		db := a.windows[0].doc
		store := db.dbView.Store
		a.openRecordPeek(db, store, sp, store.RecordByPath("Tasks/first.md"), dbview.OpenSidePeek)
		settle(wt)
		d := a.dbPeek.doc
		d.ed.SetSelection(0, 0)
		d.ed.Focus()
		wt.Frame()
		wt.Type("written in the panel ")
		settle(wt)
		if win.close() {
			t.Fatal("the window closes, nothing is asked about the text")
		}
		settle(wt)
		if err := wt.Click("保存"); err != nil {
			t.Fatal(err)
		}
		if !hasPanelText(t, a) || !win.close() {
			t.Fatal("not saved")
		}
		settle(tt)
		if a.dbPeek.open || a.isResidentDocument(d) {
			t.Fatal("the panel stays without its database")
		}
	})
}

// With autosave the panel stays when the record cannot be saved, and has the
// same question over the text that a page has.
func TestTheRecordPanelShowsAConflict(t *testing.T) {
	for _, mode := range []string{dbview.OpenSidePeek, dbview.OpenCenterPeek} {
		for why, c := range map[string]struct {
			strip, answer string
			kept          bool
		}{
			"changed": {conflictText, "保留我的修改", true},
			"dropped": {conflictText, "用磁盘上的版本", false},
			"deleted": {"文件已被移动或删除", "重新保存到原位置", true},
		} {
			for how, leave := range map[string]func(a *App, tt *ui.Tester) error{
				"close":            func(a *App, tt *ui.Tester) error { return tt.Click("关闭预览") },
				"another row":      func(a *App, tt *ui.Tester) error { peekAt(a, "Tasks/second.md", mode); return nil },
				"whole page":       func(a *App, tt *ui.Tester) error { return tt.Click("打开为整页") },
				"another document": func(a *App, tt *ui.Tester) error { a.open("Welcome.md"); return nil },
			} {
				t.Run(mode+"/"+why+"/"+how, func(t *testing.T) {
					a, tt := newTestApp(t)
					d := peekWithText(t, a, tt, mode)
					file := filepath.Join(root(a), "Tasks", "first.md")
					if why == "deleted" {
						if err := os.Remove(file); err != nil {
							t.Fatal(err)
						}
					} else if err := os.WriteFile(file, []byte("# First\n\nWritten elsewhere.\n"), 0o644); err != nil {
						t.Fatal(err)
					}
					saveSettle(tt)
					if !tt.HasText(c.strip) {
						t.Fatal("the panel does not tell that the record cannot be saved")
					}
					if err := leave(a, tt); err != nil {
						t.Fatal(err)
					}
					settle(tt)
					if !a.dbPeek.open || a.dbPeek.doc != d || !strings.Contains(d.text(), "written in the panel") || !tt.HasText(c.strip) {
						t.Fatalf("the panel is gone, shown is %s", a.doc.rel)
					}
					if err := tt.Click(c.answer); err != nil {
						t.Fatal(err)
					}
					settle(tt)
					saveSettle(tt)
					if hasPanelText(t, a) != c.kept {
						t.Fatalf("the text of the panel is in the file: %v", !c.kept)
					}
					if err := leave(a, tt); err != nil {
						t.Fatal(err)
					}
					settle(tt)
					if a.dbPeek.open && a.dbPeek.doc.rel == "Tasks/first.md" {
						t.Fatal("the panel is still there")
					}
				})
			}
		}
	}
}

// The two sides of a conflict show in the panel, too, to choose from.
func TestSettlingAConflictInTheRecordPanel(t *testing.T) {
	a, tt := newTestApp(t)
	d := peekWithText(t, a, tt, dbview.OpenSidePeek)
	writeSpaceFiles(t, a.state.ActiveSpace(), map[string]string{"Tasks/first.md": "# First\n\nWritten elsewhere.\n"})
	saveSettle(tt)
	for _, button := range []string{"逐处选择", "采用这里的修改", "完成合并"} {
		if err := tt.Click(button); err != nil {
			t.Fatal(err)
		}
		settle(tt)
	}
	if !hasPanelText(t, a) || a.dbPeek.doc != d || d.conflict || tt.HasText("完成合并") {
		t.Fatalf("saved: %v, panel: %v, conflict: %v", hasPanelText(t, a), a.dbPeek.open, d.conflict)
	}
}

// When the panel goes without a question, because its database is deleted,
// what could not be saved stays open.
func TestTheTextOutlivesTheRecordPanel(t *testing.T) {
	a, tt := newTestApp(t)
	a.trashFile = os.RemoveAll
	a.prefs.NoAutosave = true
	sp := a.state.ActiveSpace()
	d := peekWithText(t, a, tt, dbview.OpenSidePeek)
	if err := os.Remove(filepath.Join(sp.Root, "Tasks.db.md")); err != nil {
		t.Fatal(err)
	}
	a.checkDisk()
	settle(tt)
	if a.dbPeek.open {
		t.Fatal("the panel is still there")
	}
	if !a.isResidentDocument(d) || !d.hasUnsavedChanges() {
		t.Fatal("the text is gone")
	}
	a.open("Tasks/first.md")
	settle(tt)
	if a.doc != d {
		t.Fatalf("the record opens with %q", a.doc.text())
	}
	a.open("Welcome.md")
	if !a.unsaved.open {
		t.Fatal("nothing is asked about the text")
	}
}

// The records of an inline database are in its file: the panel lets go of
// them, and the database has the text.
func TestLeavingThePanelOfAnInlineRecord(t *testing.T) {
	a, tt := newTestApp(t)
	a.prefs.NoAutosave = true
	tt.Resize(1240, 800)
	db := database.NewDefault("List", database.SourceConfig{Type: database.SourceInline})
	writeSpaceFiles(t, a.state.ActiveSpace(), map[string]string{"List.db.md": encodedDatabase(t, "", db)})
	a.refreshTree()
	a.open("List.db.md")
	settle(tt)
	store := a.doc.dbView.Store
	rec, err := store.CreateRecord("One", nil, "Text")
	if err != nil {
		t.Fatal(err)
	}
	a.openRecordPeek(a.doc, store, a.doc.space, rec, dbview.OpenSidePeek)
	settle(tt)
	a.dbPeek.inlineEd.SetSelection(0, 0)
	a.dbPeek.inlineEd.Focus()
	tt.Frame()
	tt.Type("Written ")
	settle(tt)
	if err := tt.Click("关闭预览"); err != nil {
		t.Fatal(err)
	}
	settle(tt)
	if a.dbPeek.open || a.unsaved.open || !strings.Contains(store.Record(rec.ID).Body, "Written") {
		t.Fatalf("panel: %v, asked: %v, text: %q", a.dbPeek.open, a.unsaved.open, store.Record(rec.ID).Body)
	}
}

// The panel edits rich text. A record that shows as source elsewhere turns to
// rich text for it, and the panel closes when that turns it into source again:
// what is written in the one does not reach the other.
func TestTheRecordPanelOfAPageShownAsSource(t *testing.T) {
	const rel = "Tasks/first.md"
	a, tt := newTestApp(t)
	tt.Resize(2400, 900)
	sp := a.state.ActiveSpace()
	_, dbRel := seedAppDatabase(t, a, "Tasks")
	writeSpaceFiles(t, sp, map[string]string{rel: "# First\n\nBody one.\n"})
	a.refreshTree()
	a.open(dbRel)
	settle(tt)
	db := a.doc
	a.openSplit(sp, rel, false, false)
	settle(tt)
	page := a.doc
	a.toggleSource()
	settle(tt)
	writeInSource(a, tt, page.preview+"\nWritten as source.\n")

	store := db.dbView.Store
	a.openRecordPeek(db, store, sp, store.RecordByPath(rel), dbview.OpenSidePeek)
	settle(tt)
	if a.dbPeek.doc != page {
		t.Fatal("the panel does not show the record")
	}
	page.ed.SetSelection(page.ed.Len(), page.ed.Len())
	page.ed.Focus()
	tt.Frame()
	tt.Type(" In the panel.")
	saveSettle(tt)
	text, err := vault.Read(sp.Root, rel)
	if err != nil {
		t.Fatal(err)
	}
	if want := "Written as source. In the panel."; !strings.Contains(text, want) || !strings.Contains(page.text(), want) {
		t.Fatalf("%q is missing in %q or %q", want, text, page.text())
	}

	a.activateDocument(page)
	a.toggleSource()
	settle(tt)
	if a.dbPeek.open || !page.source || !strings.Contains(page.preview, "In the panel.") {
		t.Fatalf("panel: %v, source: %v, %q", a.dbPeek.open, page.source, page.preview)
	}
}

// A record without a name gets its title in the panel, and its file the name of
// it once that is saved, which opening the page does.
func TestThePageOfARecordNamedInThePanel(t *testing.T) {
	for _, how := range []string{"button", "sidebar"} {
		for _, answer := range []string{"", "保存"} {
			t.Run(how+" "+answer, func(t *testing.T) {
				a, tt := newTestApp(t)
				a.prefs.NoAutosave = answer != ""
				tt.Resize(1240, 800)
				sp := a.state.ActiveSpace()
				_, dbRel := seedAppDatabase(t, a, "Tasks")
				writeSpaceFiles(t, sp, map[string]string{"Tasks/未命名.md": "# 未命名\n"})
				a.refreshTree()
				a.open(dbRel)
				settle(tt)
				peekAt(a, "Tasks/未命名.md", dbview.OpenSidePeek)
				settle(tt)
				d := a.dbPeek.doc
				d.ed.SetSelection(0, d.ed.Len())
				d.ed.Focus()
				tt.Frame()
				tt.Type("Plan")
				tt.Frame()
				if how == "sidebar" {
					a.open(d.rel)
				} else if err := tt.Click("打开为整页"); err != nil {
					t.Fatal(err)
				}
				settle(tt)
				if answer != "" { // nothing is asked, for the text goes along
					a.saveNow()
				}
				settle(tt)
				if a.doc != d || a.doc.rel != "Tasks/Plan.md" || a.dbPeek.open {
					t.Fatalf("shown is %s, the document of the panel: %v; the panel is open: %v", a.doc.rel, a.doc == d, a.dbPeek.open)
				}
				if at := a.history[a.at]; at != (place{sp.ID, "Tasks/Plan.md"}) {
					t.Fatalf("the history is at %v", at)
				}
				d.ed.SetSelection(d.ed.Len(), d.ed.Len())
				d.ed.Focus()
				tt.Frame()
				tt.Type(" more") // the name follows the title again
				a.flush()
				var records []string
				for rel, text := range spaceFiles(t, sp) {
					if strings.HasPrefix(rel, "Tasks/") {
						records = append(records, rel+": "+text)
					}
				}
				if want := []string{"Tasks/Plan more.md: # Plan more\n"}; !slices.Equal(records, want) {
					t.Fatalf("the records are %q, want %q", records, want)
				}
			})
		}
	}
}

// The panel stays with its record as long as the page of another one does not
// open.
func TestTheRecordPanelWhenAPageDoesNotOpen(t *testing.T) {
	for _, why := range []string{"the user cancels", "its file is gone"} {
		t.Run(why, func(t *testing.T) {
			a, tt := newTestApp(t)
			d := peekWithText(t, a, tt, dbview.OpenSidePeek)
			a.flush()
			if why == "its file is gone" {
				if err := os.Remove(filepath.Join(root(a), "Tasks", "second.md")); err != nil {
					t.Fatal(err)
				}
			} else {
				a.prefs.NoAutosave = true
				if err := a.doc.dbView.Store.AddProperty(database.Property{ID: "p_new", Key: "new", Name: "New", Type: database.PropText}); err != nil {
					t.Fatal(err)
				}
				a.syncDatabaseEditsToDocs(a.doc.space, a.doc, a.doc.dbView.Store, nil)
				settle(tt)
			}
			peekAt(a, "Tasks/second.md", dbview.OpenFullPage)
			settle(tt)
			if why == "the user cancels" {
				if err := tt.Click("取消"); err != nil {
					t.Fatal(err)
				}
				settle(tt)
			}
			if !a.doc.isDatabase() || !a.dbPeek.open || a.dbPeek.doc != d || a.dbPeek.recordID != "Tasks/first.md" {
				t.Fatalf("shown is %s, the panel is open: %v, with its document: %v", a.doc.rel, a.dbPeek.open, a.dbPeek.doc == d)
			}
			d.ed.Focus()
			tt.Frame()
			tt.Type(" and more")
			a.flush()
			if text := spaceFiles(t, a.state.ActiveSpace())["Tasks/first.md"]; !strings.Contains(text, "in the panel and more") {
				t.Fatalf("the record has %q", text)
			}
		})
	}
}
