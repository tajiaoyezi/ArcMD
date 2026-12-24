package app

import (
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
