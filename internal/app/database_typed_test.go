package app

import (
	"strings"
	"testing"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/dbview"
	"github.com/egoist/mygo/ui"
)

// clickInPage presses the text name beside the sidebar the given times.
func clickInPage(t *testing.T, tt *ui.Tester, name string, times int) {
	t.Helper()
	for _, el := range tt.AccessAll() {
		if !el.Offscreen && el.Bounds.W > 0 && el.Bounds.X > 260 && el.Name == name {
			for range times {
				tt.ClickAt(el.Bounds.Center())
				tt.Frame()
			}
			return
		}
	}
	t.Fatalf("no %q to click", name)
}

// What is typed as the title of a database, in a cell or as the name of a
// record stays without Enter when a key shows something else, closes the
// window or saves. Without autosave it counts when the user is asked.
func TestTypedWithoutEnterIsKept(t *testing.T) {
	kept := map[string]func(files map[string]string) bool{
		"title": func(files map[string]string) bool { return files["Plan.db.md"] != "" && files["Plan/a.md"] != "" },
		"cell":  func(files map[string]string) bool { return strings.Contains(files["Goals/a.md"], "score: Plan") },
		"name":  func(files map[string]string) bool { return strings.Contains(files["Goals/a.md"], "# Plan") },
	}
	for how, leave := range map[string]func(t *testing.T, a *App, tt *ui.Tester){
		"back":            func(t *testing.T, a *App, tt *ui.Tester) { tt.Key(ui.Cmd, ui.KeyBracketLeft) },
		"next space":      func(t *testing.T, a *App, tt *ui.Tester) { tt.Key(ui.Cmd|ui.Alt, ui.KeyRight) },
		"space by number": func(t *testing.T, a *App, tt *ui.Tester) { tt.Key(ui.Ctrl, ui.Key2) },
		"save":            func(t *testing.T, a *App, tt *ui.Tester) { tt.Key(ui.Cmd, ui.KeyS) },
		"quit": func(t *testing.T, a *App, tt *ui.Tester) {
			a.quitting = true
			a.closeMain(&fakeMainWindow{}, "windows")
		},
		"close": func(t *testing.T, a *App, tt *ui.Tester) { a.closeMain(&fakeMainWindow{}, "darwin") },
	} {
		for what := range kept {
			for _, autosave := range []bool{true, false} {
				t.Run(what+" "+how+map[bool]string{false: " without autosave"}[autosave], func(t *testing.T) {
					a, tt := newTestApp(t)
					a.prefs.NoAutosave = !autosave
					tt.Resize(2400, 900)
					sp := a.state.ActiveSpace()
					a.state.Add("Other", t.TempDir())
					a.state.SetActive(sp.ID)
					goals := database.NewDefault("Goals", database.SourceConfig{Type: database.SourceFolder})
					goals.Properties = append(goals.Properties, database.Property{ID: "p_score", Key: "score", Name: "Score", Type: database.PropText})
					for i := range goals.Views {
						goals.Views[i].Properties = append(goals.Views[i].Properties, database.ViewProperty{PropertyID: "p_score", Visible: true})
					}
					writeSpaceFiles(t, sp, map[string]string{
						"Goals.db.md": encodedDatabase(t, "", goals),
						"Goals/a.md":  "---\nscore: seven\n---\n\n# Alpha\n",
						"Note.md":     "# Note\n",
					})
					a.refreshTree()
					a.open("Note.md")
					settle(tt)
					a.open("Goals.db.md")
					settle(tt)
					switch what {
					case "title":
						clickInPage(t, tt, "Goals", 1)
					case "cell":
						clickInPage(t, tt, "seven", 2)
					case "name":
						peekAt(a, "Goals/a.md", dbview.OpenSidePeek)
						settle(tt)
						clickInPage(t, tt, "重命名", 1)
						settle(tt)
					}
					tt.Frame()
					tt.Key(ui.Ctrl, ui.KeyA)
					tt.Type("Plan")
					tt.Frame()
					if files := spaceFiles(t, sp); kept[what](files) {
						t.Fatal("saved already")
					}
					leave(t, a, tt)
					settle(tt)
					if a.unsaved.open {
						if autosave {
							t.Fatal("asked with autosave on")
						}
						if err := tt.Click("保存"); err != nil {
							t.Fatal(err)
						}
						settle(tt)
					}
					if files := spaceFiles(t, sp); !kept[what](files) {
						t.Fatalf("what was typed is gone: %q", files["Goals/a.md"])
					}
				})
			}
		}
	}
}

// The same in a database that has its own window, which closes.
func TestTypedInAWindowThatCloses(t *testing.T) {
	a, _ := newTestApp(t)
	var win *fakeWindow
	a.newWindow = func(title string, view func(), close func() bool) windowHandle {
		win = &fakeWindow{title: title, view: view, close: close}
		return win
	}
	sp := a.state.ActiveSpace()
	_, dbRel := seedAppDatabase(t, a, "Goals")
	a.openInWindow(sp, dbRel)
	wt := ui.NewTester(win.view, 1240, 800)
	settle(wt)
	a.windows[0].doc.dbView.TitleDraft = "Goals"
	a.windows[0].doc.dbView.TitleFocusPending = true
	a.windows[0].doc.dbView.EditingTitle.Set(true)
	settle(wt)
	wt.Key(ui.Ctrl, ui.KeyA)
	wt.Type("Plan")
	wt.Frame()
	if !win.close() {
		t.Fatalf("the window stays: %v", a.notices)
	}
	if files := spaceFiles(t, sp); files["Plan.db.md"] == "" || files["Goals.db.md"] != "" {
		t.Fatal("what was typed is gone")
	}
}
