package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/space"
	"github.com/egoist/mygo/ui"
)

// Without autosave a document that is closed for good asks what to do with what
// was written in it.
func TestClosingADocumentWithEdits(t *testing.T) {
	for how, end := range map[string]func(a *App, sp *space.Space){
		"a pinned one in a pane": func(a *App, sp *space.Space) { a.closeOpen(sp, "Journal/Ideas.md") },
		"to the trash":           func(a *App, sp *space.Space) { a.trash("Journal/Ideas.md") },
		"with its folder":        func(a *App, sp *space.Space) { a.trash("Journal") },
	} {
		for _, answer := range []string{"取消", "保存", "不保存"} {
			t.Run(how+" "+answer, func(t *testing.T) {
				a, tt := newTestApp(t)
				a.trashFile = os.RemoveAll
				sp := a.state.ActiveSpace()
				at := filepath.Join(sp.Root, "Journal", "Ideas.md")
				a.open("Journal/Ideas.md")
				pane := how == "a pinned one in a pane"
				if pane {
					a.togglePin(sp, "Journal/Ideas.md")
					a.openSplit(sp, "Welcome.md", false, false)
				}
				settle(tt)
				draft := a.residentDocument(sp.ID, "Journal/Ideas.md")
				a.activateDocument(draft)
				a.prefs.NoAutosave = true
				caretAtEnd(a, tt)
				tt.Type(" unsaved text")
				settle(tt)

				end(a, sp)
				settle(tt)
				if !a.unsaved.open || a.residentDocument(sp.ID, "Journal/Ideas.md") != draft {
					t.Fatal("nothing is asked about the text")
				}
				if err := tt.Click(answer); err != nil {
					t.Fatal(err)
				}
				settle(tt)
				open := a.residentDocument(sp.ID, "Journal/Ideas.md")
				if answer == "取消" {
					if open != draft || !draft.hasUnsavedChanges() {
						t.Fatal("the text is gone")
					}
					return
				}
				if open != nil {
					t.Fatal("the document is still open")
				}
				if !pane {
					items, err := a.bin.List(time.Now())
					if err != nil || len(items) != 1 {
						t.Fatalf("%d copies are kept, %v", len(items), err)
					}
					at = filepath.Join(a.bin.Dir, items[0].ID, "item")
					if how == "with its folder" {
						at = filepath.Join(at, "Ideas.md")
					}
				}
				text, err := os.ReadFile(at)
				if err != nil {
					t.Fatal(err)
				}
				if saved := strings.Contains(string(text), "unsaved text"); saved != (answer == "保存") {
					t.Fatalf("saved %v: %q", saved, text)
				}
			})
		}
	}
}

// Saving a new document names its file for its title. What was asked for goes on
// with the file of that name.
func TestLeavingADocumentNamedForItsTitle(t *testing.T) {
	for how, end := range map[string]func(a *App, sp *space.Space, rel string){
		"to the trash":                func(a *App, _ *space.Space, rel string) { a.trash(rel) },
		"closing a pinned one":        (*App).closeOpen,
		"closing it in a pane":        (*App).closeOpen,
		"closing it behind another":   (*App).closeOpen,
		"unpinning it behind another": (*App).togglePin,
	} {
		for _, autosave := range []bool{false, true} {
			behind := strings.HasSuffix(how, "behind another")
			if behind && autosave {
				continue // leaving it saves it
			}
			t.Run(fmt.Sprintf("%s, autosave %v", how, autosave), func(t *testing.T) {
				a, tt := newTestApp(t)
				a.trashFile = os.Remove
				a.prefs.NoAutosave = !autosave
				sp := a.state.ActiveSpace()
				a.newDoc("")
				settle(tt)
				d := a.doc
				if how != "to the trash" {
					a.togglePin(sp, d.rel)
				}
				if how == "closing it in a pane" {
					a.openSplit(sp, "Welcome.md", true, false)
					a.activateDocument(d)
				}
				tt.Frame()
				d.ed.Focus()
				tt.Frame()
				tt.Type("Spring")
				if behind {
					a.open("Welcome.md")
				}
				tt.Frame()
				if d.rel != "未命名.md" || !d.hasUnsavedChanges() {
					t.Fatalf("%s is saved already", d.rel)
				}

				end(a, sp, d.rel)
				if !autosave {
					settle(tt)
					if err := tt.Click("保存"); err != nil {
						t.Fatal(err)
					}
				}
				tt.Frame()
				if tt.HasText("失败") || a.unsaved.open {
					t.Fatalf("told %q", tt.Texts())
				}
				settle(tt)
				if a.residentDocument(sp.ID, "Spring.md") != nil {
					t.Fatal("the document is still open")
				}
				at := filepath.Join(sp.Root, "Spring.md")
				if how == "to the trash" {
					items, err := a.bin.List(time.Now())
					if err != nil || len(items) != 1 || items[0].Path != "Spring.md" {
						t.Fatalf("copies that are kept: %+v, %v", items, err)
					}
					at = filepath.Join(a.bin.Dir, items[0].ID, "item")
				}
				if text, err := os.ReadFile(at); err != nil || !strings.Contains(string(text), "Spring") {
					t.Fatalf("saved %q, %v", text, err)
				}
				if pinned := strings.HasPrefix(how, "closing"); sp.IsPinned("Spring.md") != pinned || len(sp.Pins) > 1 {
					t.Fatalf("pins: %v", sp.Pins)
				}
			})
		}
	}
}

// The row of a table takes its document along, with what was written in it.
func TestDeletingARowWhoseDocumentHasEdits(t *testing.T) {
	for _, pinned := range []bool{false, true} {
		a, tt := newTestApp(t)
		a.trashFile = os.Remove
		sp := a.state.ActiveSpace()
		if err := os.MkdirAll(filepath.Join(sp.Root, "Tasks"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(sp.Root, "Tasks", "One.md"), []byte("# One\n\nText\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		a.newDatabaseNamed("", "Tasks")
		settle(tt)
		table := a.doc
		if table == nil || !table.isDatabase() || len(table.dbView.Store.Records()) != 1 {
			t.Fatalf("no table with a row")
		}
		a.prefs.NoAutosave = true
		if pinned {
			a.togglePin(sp, "Tasks/One.md")
		}
		a.openSplit(sp, "Tasks/One.md", false, false)
		settle(tt)
		caretAtEnd(a, tt)
		tt.Type(" unsaved text")
		settle(tt)

		a.databaseOptionsFor(table).OnTrashRecords([]string{"Tasks/One.md"})
		settle(tt)
		if a.unsaved.open || a.split != nil || a.doc != table {
			t.Fatalf("pinned %v: asked %v, in panes %v", pinned, a.unsaved.open, a.split != nil)
		}
		items, err := a.bin.List(time.Now())
		if err != nil || len(items) != 1 {
			t.Fatalf("pinned %v: %d copies are kept, %v", pinned, len(items), err)
		}
		if text, err := os.ReadFile(filepath.Join(a.bin.Dir, items[0].ID, "item")); err != nil || !strings.Contains(string(text), "unsaved text") {
			t.Fatalf("pinned %v: the copy is %q, %v", pinned, text, err)
		}
	}
}

// Without autosave a document keeps what was written in it while another space
// shows. Going back to another document of its space asks about that first.
func TestOpeningAnotherDocumentInASpaceLeftWithEdits(t *testing.T) {
	for how, open := range map[string]func(a *App, home string){
		"search":  func(a *App, home string) { a.openAnywhere(home, "First.md") },
		"history": func(a *App, home string) { a.goHistory(-1) },
		"split":   func(a *App, home string) { a.openAnywhere(home, "Second.md") },
	} {
		for _, answer := range []string{"取消", "保存", "不保存"} {
			t.Run(how+" "+answer, func(t *testing.T) {
				a, tt := newTestApp(t)
				home := a.state.ActiveSpace()
				other := a.state.Add("Work", t.TempDir())
				for _, at := range []string{filepath.Join(home.Root, "First.md"), filepath.Join(home.Root, "Second.md"), filepath.Join(home.Root, "Third.md"), filepath.Join(other.Root, "Plan.md")} {
					if err := os.WriteFile(at, []byte("# "+filepath.Base(at)+"\n"), 0o644); err != nil {
						t.Fatal(err)
					}
				}
				a.state.SetActive(home.ID)
				a.refreshTree()
				if how == "split" {
					a.openPickedInSplit(home, []string{"Second.md", "Third.md"})
					settle(tt)
				}
				want := "First.md"
				if how == "split" {
					want = "Second.md"
				}
				a.open("First.md")
				a.open("Journal/Ideas.md")
				settle(tt)
				a.prefs.NoAutosave = true
				draft := a.doc
				caretAtEnd(a, tt)
				tt.Type(" unsaved text")
				a.switchSpace(other.ID)
				a.open("Plan.md")
				if how == "history" { // the draft is not the last one of its space
					a.history = []place{{home.ID, "First.md"}, {other.ID, "Plan.md"}}
					a.at = 1
				}
				settle(tt)

				open(a, home.ID)
				settle(tt)
				if !a.unsaved.open || a.doc != draft {
					t.Fatalf("nothing is asked about the text, %s shows", a.doc.rel)
				}
				if err := tt.Click(answer); err != nil {
					t.Fatal(err)
				}
				settle(tt)
				text, err := os.ReadFile(filepath.Join(home.Root, "Journal", "Ideas.md"))
				if err != nil {
					t.Fatal(err)
				}
				if saved := strings.Contains(string(text), "unsaved text"); saved != (answer == "保存") {
					t.Fatalf("saved %v: %q", saved, text)
				}
				if answer == "取消" {
					if a.doc != draft || !draft.hasUnsavedChanges() || how == "history" && a.at != 1 {
						t.Fatalf("the text is gone, %s shows, at %d", a.doc.rel, a.at)
					}
					tt.Key(ui.Cmd, ui.KeyS)
					settle(tt)
					if draft.hasUnsavedChanges() {
						t.Fatal("it cannot be saved any more")
					}
					return
				}
				if a.doc.rel != want || a.doc.space != home || how == "history" && a.at != 0 {
					t.Fatalf("%s shows, at %d", a.doc.rel, a.at)
				}
			})
		}
	}
}

// Several documents that are closed at once are asked about once. One of them
// gets its name from its title when it is saved.
func TestClosingPickedDocumentsWithEdits(t *testing.T) {
	for _, answer := range []string{"取消", "保存", "不保存", ""} {
		t.Run(answer, func(t *testing.T) {
			a, tt := newTestApp(t)
			sp := a.state.ActiveSpace()
			a.newDoc("")
			settle(tt)
			fresh := a.doc.rel
			picked := []string{fresh, "Journal/Ideas.md", "Welcome.md"}
			a.prefs.NoAutosave = true
			for _, rel := range picked {
				a.togglePin(sp, rel)
				a.open(rel)
				settle(tt)
				if rel != "Journal/Ideas.md" {
					caretAtEnd(a, tt)
					tt.Type("unsaved text")
					settle(tt)
				}
			}
			a.picksSpace, a.picks = sp.ID, map[string]bool{}
			for _, rel := range picked {
				a.picks[rel] = true
			}
			if n := len(a.residentDocuments()); n != 3 {
				t.Fatalf("setup: %d documents are open", n)
			}

			if answer == "" { // with autosave
				a.open(fresh)
				a.prefs.NoAutosave = false
			}
			a.closePicked(sp, picked)
			settle(tt)
			if answer != "" {
				if !a.unsaved.open || len(a.residentDocuments()) != 3 {
					t.Fatal("nothing is asked about the texts")
				}
				if err := tt.Click(answer); err != nil {
					t.Fatal(err)
				}
				settle(tt)
			}
			if a.unsaved.open {
				t.Fatal("asked again")
			}
			if answer == "取消" {
				if len(a.residentDocuments()) != 3 || len(a.picks) != 3 {
					t.Fatalf("%d are open, %d picked", len(a.residentDocuments()), len(a.picks))
				}
				return
			}
			if n := len(a.residentDocuments()); n != 0 || len(a.picks) != 0 {
				t.Fatalf("%d are open, %d picked", n, len(a.picks))
			}
			for _, rel := range []string{"unsaved text.md", "Welcome.md"} {
				text, err := os.ReadFile(filepath.Join(sp.Root, rel))
				if saved := err == nil && strings.Contains(string(text), "unsaved text"); saved != (answer != "不保存") {
					t.Fatalf("%s: saved %v, %v", rel, saved, err)
				}
			}
		})
	}
}

// A document with a window of its own that is to show in the main one does so
// when the user has answered.
func TestWindowBackToMainWithEdits(t *testing.T) {
	for _, answer := range []string{"取消", "保存", "不保存"} {
		t.Run(answer, func(t *testing.T) {
			a, tt := newTestApp(t)
			sp := a.state.ActiveSpace()
			a.newWindow = func(title string, view func(), close func() bool) windowHandle {
				return &fakeWindow{title: title, view: view, close: close}
			}
			a.open("Journal/Ideas.md")
			settle(tt)
			a.prefs.NoAutosave = true
			caretAtEnd(a, tt)
			tt.Type(" unsaved text")
			a.openInWindow(sp, "Journal/Ideas.md")
			settle(tt)
			a.open("Welcome.md")
			settle(tt)

			a.backToMain(a.windows[0])
			settle(tt)
			if !a.unsaved.open || a.doc.rel != "Welcome.md" || a.windows[0].win.(*fakeWindow).focused == 0 {
				t.Fatalf("asked %v, %s shows, focused %d", a.unsaved.open, a.doc.rel, a.windows[0].win.(*fakeWindow).focused)
			}
			if err := tt.Click(answer); err != nil {
				t.Fatal(err)
			}
			settle(tt)
			if answer == "取消" {
				if len(a.windows) != 1 || a.doc.rel != "Welcome.md" {
					t.Fatalf("%d windows, %s shows", len(a.windows), a.doc.rel)
				}
				return
			}
			if len(a.windows) != 0 || a.doc.rel != "Journal/Ideas.md" || a.doc.hasUnsavedChanges() {
				t.Fatalf("%d windows, %s shows, unsaved %v", len(a.windows), a.doc.rel, a.doc.hasUnsavedChanges())
			}
			text, err := os.ReadFile(filepath.Join(sp.Root, "Journal", "Ideas.md"))
			if saved := strings.Contains(string(text), "unsaved text"); err != nil || saved != (answer == "保存") {
				t.Fatalf("saved %v, %v", saved, err)
			}
		})
	}
}
