package app

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/space"
	"github.com/Ciao1019/ArcMD/internal/trashbin"
	"github.com/Ciao1019/ArcMD/internal/vault"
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

func TestMovingADocumentNamedForItsTitle(t *testing.T) {
	for how, c := range map[string]struct {
		move func(a *App, sp, other *space.Space, rel string)
		to   string // starts with "other/" in the other space
	}{
		"by its menu":                    {func(a *App, _, _ *space.Space, rel string) { a.moveInto(rel, "Journal") }, "Journal/Spring.md"},
		"by dragging it":                 {func(a *App, _, _ *space.Space, rel string) { a.placeEntry(rel, "Journal", 0) }, "Journal/Spring.md"},
		"by dragging it with another":    {func(a *App, _, _ *space.Space, rel string) { a.placeEntries([]string{rel, "Welcome.md"}, "Journal", 0) }, "Journal/Spring.md"},
		"in the library":                 {func(a *App, sp, _ *space.Space, rel string) { a.moveInSpace(sp, rel, "Journal") }, "Journal/Spring.md"},
		"into a new folder":              {func(a *App, _, _ *space.Space, rel string) { a.newFolderWith(rel) }, "新建文件夹/Spring.md"},
		"into a new folder with another": {func(a *App, _, _ *space.Space, rel string) { a.newFolderWithGroup([]string{"Welcome.md", rel}) }, "新建文件夹/Spring.md"},
		"to another space":               {func(a *App, sp, other *space.Space, rel string) { a.moveAcross(sp.ID, rel, other.ID, "") }, "other/Spring.md"},
		"to another space with another": {func(a *App, sp, other *space.Space, rel string) {
			a.moveGroupAcross(sp.ID, []string{"Welcome.md", rel}, other.ID, "")
		}, "other/Spring.md"},
		"into a window":                   {func(a *App, sp, _ *space.Space, rel string) { a.openInWindow(sp, rel) }, "Spring.md"},
		"beside another":                  {func(a *App, sp, _ *space.Space, rel string) { a.openPickedInSplit(sp, []string{rel, "Welcome.md"}) }, "Spring.md"},
		"by an agent":                     {agentDoes("move", `"toDir":"Journal"`), "Journal/Spring.md"},
		"by an agent, to another space":   {agentDoes("move", `"toSpace":"Other"`), "other/Spring.md"},
		"by an agent, under another name": {agentDoes("rename", `"newName":"Summer"`), "Summer.md"},
	} {
		t.Run(how, func(t *testing.T) {
			a, tt := newTestApp(t)
			sp := a.state.ActiveSpace()
			other := a.state.Add("Other", t.TempDir())
			a.newWindow = func(title string, view func(), close func() bool) windowHandle {
				return &fakeWindow{title: title, view: view, close: close}
			}
			d := newDocWithTitle(a, tt, "Spring")
			c.move(a, sp, other, d.rel)
			settle(tt)
			if tt.HasText("失败") || tt.HasText("无法") {
				t.Fatalf("told %q", tt.Texts())
			}
			in, rel := sp, c.to
			if there, ok := strings.CutPrefix(rel, "other/"); ok {
				in, rel = other, there
			}
			if d.space != in || d.rel != rel || a.residentDocument(in.ID, rel) != d {
				t.Fatalf("the document is %s of %s", d.rel, d.space.Name)
			}
			if text, err := os.ReadFile(filepath.Join(in.Root, rel)); err != nil || !strings.Contains(string(text), "Spring") {
				t.Fatalf("saved %q, %v", text, err)
			}
			if s := a.split; s != nil && s.panes[0].history[0].rel != rel {
				t.Fatalf("the pane goes back to %s", s.panes[0].history[0].rel)
			}
		})
	}
}

// The row of a new document is given a name, and meanwhile the document is saved.
func TestRenamingADocumentNamedForItsTitle(t *testing.T) {
	a, tt := newTestApp(t)
	d := newDocWithTitle(a, tt, "Spring")
	a.renameIn(d.space, d.rel)
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("Summer")
	tt.Advance(3 * time.Second)
	tt.Frame()
	if d.hasUnsavedChanges() || a.renaming != d.rel || a.newName != "Summer" {
		t.Fatalf("%s is being renamed to %q", a.renaming, a.newName)
	}
	tt.Key(0, ui.KeyEnter)
	settle(tt)
	if d.rel != "Summer.md" || a.renaming != "" {
		t.Fatalf("the document is %s, and %q is being renamed", d.rel, a.renaming)
	}
}

func TestTrashingADocumentNamedForItsTitle(t *testing.T) {
	for how, trash := range map[string]func(a *App, sp, other *space.Space, rel string){
		"with another": func(a *App, _, _ *space.Space, rel string) { a.trashGroup([]string{rel, "Welcome.md"}) },
		"by an agent": func(a *App, sp, _ *space.Space, rel string) {
			a.controlExec = func(fn func() (any, error)) (any, error) { return fn() }
			if _, err := a.ctlDocDelete([]byte(`{"op":"trash","path":"` + rel + `"}`)); err != nil {
				a.notify("失败：%v", err)
			}
		},
	} {
		t.Run(how, func(t *testing.T) {
			a, tt := newTestApp(t)
			a.trashFile = os.Remove
			sp := a.state.ActiveSpace()
			d := newDocWithTitle(a, tt, "Spring")
			trash(a, sp, nil, d.rel)
			tt.Frame()
			if tt.HasText("失败") {
				t.Fatalf("told %q", tt.Texts())
			}
			items, err := a.bin.List(time.Now())
			if err != nil || !slices.ContainsFunc(items, func(it trashbin.Item) bool { return it.Path == "Spring.md" }) {
				t.Fatalf("copies that are kept: %+v, %v", items, err)
			}
			if a.residentDocument(sp.ID, "Spring.md") != nil || a.exists(sp, "Spring.md") {
				t.Fatal("the document is still there")
			}
		})
	}
}

// Without autosave an action saves or asks about what it is about. What was
// written in any other document stays there, unsaved.
func TestEditsElsewhereStayUnsaved(t *testing.T) {
	both := []string{"Plan.md", "Tasks.md"}
	agent := func(op, how string) func(a *App, sp, other *space.Space) {
		return func(a *App, sp, other *space.Space) { agentDoes(op, how)(a, sp, other, "Plan.md") }
	}
	for how, do := range map[string]func(a *App, sp, other *space.Space){
		"moving one by its menu":    func(a *App, _, _ *space.Space) { a.moveInto("Plan.md", "Journal") },
		"dragging one":              func(a *App, _, _ *space.Space) { a.placeEntry("Plan.md", "Journal", 0) },
		"dragging two":              func(a *App, _, _ *space.Space) { a.placeEntries(both, "Journal", 0) },
		"moving one in the library": func(a *App, sp, _ *space.Space) { a.moveInSpace(sp, "Plan.md", "Journal") },
		"moving one across":         func(a *App, sp, other *space.Space) { a.moveAcross(sp.ID, "Plan.md", other.ID, "") },
		"moving two across":         func(a *App, sp, other *space.Space) { a.moveGroupAcross(sp.ID, both, other.ID, "") },
		"a new folder with two":     func(a *App, _, _ *space.Space) { a.newFolderWithGroup(both) },
		"deleting two":              func(a *App, _, _ *space.Space) { a.trashGroup(both) },
		"the history":               func(a *App, _, _ *space.Space) { a.openVersions() },
		"a milestone": func(a *App, _, _ *space.Space) {
			a.openVersions()
			a.versions.createLabel = "Spring"
			a.createMilestone()
		},
		"an agent moving one":   agent("move", `"toDir":"Journal"`),
		"an agent renaming one": agent("rename", `"newName":"Summer"`),
		"an agent deleting one": func(a *App, sp, _ *space.Space) {
			a.controlExec = func(fn func() (any, error)) (any, error) { return fn() }
			if _, err := a.safeTrashInSpace(sp, "Plan.md"); err != nil {
				a.notify("失败：%v", err)
			}
		},
		"an agent removing a space": func(a *App, _, other *space.Space) {
			a.controlExec = func(fn func() (any, error)) (any, error) { return fn() }
			if _, err := a.ctlSpaceRemove([]byte(`{"space":"` + other.ID + `"}`)); err != nil {
				a.notify("失败：%v", err)
			}
		},
		"opening a folder":        func(a *App, _, other *space.Space) { a.openSystemFile(other.Root) },
		"a chart as a whiteboard": func(a *App, _, _ *space.Space) { a.saveMermaidAsWhiteboard("graph TD\n  A --> B") },
	} {
		t.Run(how, func(t *testing.T) {
			a, tt := newTestApp(t)
			a.trashFile = os.RemoveAll
			sp, other := a.state.ActiveSpace(), a.state.Add("Other", t.TempDir())
			for _, rel := range both {
				if err := os.WriteFile(filepath.Join(sp.Root, rel), []byte("# "+rel+"\n\nText\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			a.refreshTree()
			a.prefs.NoAutosave = true
			a.togglePin(sp, "Welcome.md")
			a.open("Welcome.md")
			settle(tt)
			unrelated := a.doc
			caretAtEnd(a, tt)
			tt.Type(" a draft")
			a.open("Plan.md")
			settle(tt)
			caretAtEnd(a, tt)
			tt.Type(" of the plan")
			settle(tt)

			do(a, sp, other)
			tt.Frame()
			if a.unsaved.open {
				if !tt.HasText("保存对「Plan」的修改吗？") {
					t.Fatalf("asked %q", tt.Texts())
				}
				if err := tt.Click("保存"); err != nil {
					t.Fatal(err)
				}
			}
			settle(tt)
			if tt.HasText("失败") || a.unsaved.open {
				t.Fatalf("told %q", tt.Texts())
			}
			disk, err := os.ReadFile(filepath.Join(sp.Root, "Welcome.md"))
			if err != nil || strings.Contains(string(disk), "a draft") {
				t.Errorf("it was saved, too: %q, %v", disk, err)
			}
			if a.residentDocument(sp.ID, "Welcome.md") != unrelated || !strings.Contains(unrelated.text(), "a draft") {
				t.Error("what was written there is gone")
			}
			kept := slices.ContainsFunc(a.residentDocuments(), func(d *document) bool { return strings.Contains(d.text(), "of the plan") })
			files := []string{filepath.Join(sp.Root, "Plan.md")}
			items, _ := a.bin.List(time.Now())
			for _, it := range items {
				files = append(files, filepath.Join(a.bin.Dir, it.ID, "item"))
			}
			for _, file := range files {
				text, _ := os.ReadFile(file)
				kept = kept || strings.Contains(string(text), "of the plan")
			}
			if !kept {
				t.Error("what was written in the plan is gone")
			}
		})
	}
}

// Several documents of the external space are asked about once, and before one
// of them goes.
func TestRemovingExternalDocumentsWithEdits(t *testing.T) {
	for _, answer := range []string{"取消", "保存", "不保存"} {
		t.Run(answer, func(t *testing.T) {
			a, tt := newExternalTestApp(t)
			a.prefs.NoAutosave = true
			one, two := externalFile(t, "One.md", "# One\n"), externalFile(t, "Two.md", "# Two\n")
			for _, file := range []string{one, two} {
				a.openSystemFile(file)
				settle(tt)
				if file == one {
					a.togglePin(a.doc.space, a.doc.rel)
				}
				caretAtEnd(a, tt)
				tt.Type(" unsaved text")
				settle(tt)
			}
			sp := a.doc.space
			a.trashGroup([]string{"One.md", "Two.md"})
			settle(tt)
			if !a.unsaved.open || len(a.unsaved.docs) != 2 || len(sp.ExternalFiles) != 2 {
				t.Fatalf("asked %v about %d, %d are left", a.unsaved.open, len(a.unsaved.docs), len(sp.ExternalFiles))
			}
			if err := tt.Click(answer); err != nil {
				t.Fatal(err)
			}
			settle(tt)
			want := 0
			if answer == "取消" {
				want = 2
			}
			open := 0
			for _, d := range a.residentDocuments() {
				if d.space == sp {
					open++
				}
			}
			if a.unsaved.open || len(sp.ExternalFiles) != want || open != want {
				t.Fatalf("asked again %v, %d are left, %d open", a.unsaved.open, len(sp.ExternalFiles), open)
			}
			for _, file := range []string{one, two} {
				text, err := os.ReadFile(file)
				if saved := strings.Contains(string(text), "unsaved text"); err != nil || saved != (answer == "保存") {
					t.Fatalf("%s: saved %v, %v", file, saved, err)
				}
			}
		})
	}
}

// newDocWithTitle opens a new document and writes its title, which is not saved
// yet.
func newDocWithTitle(a *App, tt *ui.Tester, title string) *document {
	a.newDoc("")
	settle(tt)
	d := a.doc
	d.ed.Focus()
	tt.Frame()
	tt.Type(title)
	tt.Frame()
	if d.rel != "未命名.md" || !d.hasUnsavedChanges() {
		panic(d.rel + " is saved already")
	}
	return d
}

func agentDoes(op, how string) func(a *App, sp, other *space.Space, rel string) {
	return func(a *App, _, _ *space.Space, rel string) {
		a.controlExec = func(fn func() (any, error)) (any, error) { return fn() }
		if _, err := a.ctlDocOrganize([]byte(`{"op":"` + op + `","path":"` + rel + `",` + how + `}`)); err != nil {
			a.notify("失败：%v", err)
		}
	}
}

// The row of a table takes its document along, with what was written in it.
func TestDeletingARowWhoseDocumentHasEdits(t *testing.T) {
	for _, pinned := range []bool{false, true} {
		a, tt := newTestApp(t)
		a.trashFile = os.Remove
		sp := a.state.ActiveSpace()
		db := database.NewDefault("Tasks", database.SourceConfig{Type: database.SourceFolder})
		writeSpaceFiles(t, sp, map[string]string{"Tasks.db.md": encodedDatabase(t, "", db), "Tasks/One.md": "# One\n\nText\n"})
		a.refreshTree()
		a.open("Tasks.db.md")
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

// A database takes its records along to where it moves. What was written in one
// of them is saved first, as it is in a document that moves.
func TestMovingADatabaseWhoseRecordHasEdits(t *testing.T) {
	for how, c := range map[string]struct {
		move func(a *App, sp, other *space.Space)
		to   string
	}{
		"to a folder":             {func(a *App, _, _ *space.Space) { a.moveInto("Tasks.db.md", "Work") }, "Work/Tasks/a.md"},
		"to a folder with others": {func(a *App, _, _ *space.Space) { a.placeEntries([]string{"Tasks.db.md", "Welcome.md"}, "Work", 0) }, "Work/Tasks/a.md"},
		"to another space":        {func(a *App, sp, other *space.Space) { a.moveAcross(sp.ID, "Tasks.db.md", other.ID, "") }, "other/Tasks/a.md"},
		"to another space with others": {func(a *App, sp, other *space.Space) {
			a.moveGroupAcross(sp.ID, []string{"Tasks.db.md", "Welcome.md"}, other.ID, "")
		}, "other/Tasks/a.md"},
		"by an agent": {func(a *App, sp, other *space.Space) {
			agentDoes("move", `"toDir":"Work"`)(a, sp, other, "Tasks.db.md")
		}, "Work/Tasks/a.md"},
		"to another name": {func(a *App, _, _ *space.Space) { renameInList(a, "Tasks.db.md", "Jobs") }, "Jobs/a.md"},
	} {
		t.Run(how, func(t *testing.T) {
			a, tt := newTestApp(t)
			sp := a.state.ActiveSpace()
			other := a.state.Add("Other", filepath.Join(t.TempDir(), "other"))
			seedAppDatabase(t, a, "Tasks")
			writeSpaceFiles(t, sp, map[string]string{"Tasks/a.md": "# Task a\n\nText\n"})
			for _, dir := range []string{other.Root, filepath.Join(sp.Root, "Work")} {
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			a.refreshTree()
			a.prefs.NoAutosave = true
			a.open("Tasks/a.md")
			settle(tt)
			caretAtEnd(a, tt)
			tt.Type(" unsaved text")
			settle(tt)
			d := a.doc
			if !d.hasUnsavedChanges() {
				t.Fatal("it is saved already")
			}

			c.move(a, sp, other)
			settle(tt)
			file := filepath.Join(sp.Root, c.to)
			if rel, ok := strings.CutPrefix(c.to, "other/"); ok {
				file = filepath.Join(other.Root, rel)
			}
			text, err := os.ReadFile(file)
			if err != nil {
				t.Fatalf("told %q; %v", tt.Texts(), err)
			}
			// A new name leaves the text for the user to save.
			saved := strings.Contains(string(text), "unsaved text")
			if !strings.Contains(d.text(), "unsaved text") || saved == d.hasUnsavedChanges() || !saved && how != "to another name" {
				t.Errorf("saved %v, to be saved %v; the editor has %q", saved, d.hasUnsavedChanges(), d.text())
			}
		})
	}
}

// Without autosave a document goes to another space, and the window with it.
// It takes the place of the one that space was left with, whose text is only
// in its editor: the user is asked about that first.
func TestMovingADocumentToASpaceLeftWithEdits(t *testing.T) {
	for how, move := range map[string]func(a *App, from, to string){
		"one": func(a *App, from, to string) { a.moveAcross(from, "Journal/Ideas.md", to, "") },
		"several": func(a *App, from, to string) {
			a.moveGroupAcross(from, []string{"Welcome.md", "Journal/Ideas.md"}, to, "")
		},
	} {
		for _, answer := range []string{"取消", "保存", "不保存"} {
			t.Run(how+" "+answer, func(t *testing.T) {
				a, tt := newTestApp(t)
				a.prefs.NoAutosave = true
				home := a.state.ActiveSpace()
				work := a.state.Add("Work", t.TempDir())
				writeSpaceFiles(t, work, map[string]string{"Plan.md": "# Plan\n", "Next.md": "# Next\n"})
				a.switchSpace(work.ID)
				a.open("Plan.md")
				settle(tt)
				draft := a.doc
				caretAtEnd(a, tt)
				tt.Type(" unsaved text")
				a.switchSpace(home.ID)
				a.open("Journal/Ideas.md")
				settle(tt)

				move(a, home.ID, work.ID)
				settle(tt)
				if !a.unsaved.open || !tt.HasText("保存对「Plan」的修改吗？") || exists(work, "Ideas.md") {
					t.Fatalf("nothing is asked about the text: %q", tt.Texts())
				}
				if err := tt.Click(answer); err != nil {
					t.Fatal(err)
				}
				settle(tt)
				text, err := vault.Read(work.Root, "Plan.md")
				if saved := strings.Contains(text, "unsaved text"); err != nil || saved != (answer == "保存") {
					t.Fatalf("saved %v: %q, %v", saved, text, err)
				}
				if answer == "取消" {
					if a.state.ActiveSpace() != home || a.residentDocument(work.ID, "Plan.md") != draft || !draft.hasUnsavedChanges() || exists(work, "Ideas.md") {
						t.Fatal("it did not stay as it was")
					}
					return
				}
				if a.state.ActiveSpace() != work || a.doc == nil || a.doc.rel != "Ideas.md" {
					t.Fatal("the window did not go along")
				}
				a.open("Next.md")
				settle(tt)
				if a.unsaved.open || a.doc.rel != "Next.md" {
					t.Fatal("asked again")
				}
			})
		}
	}
}

// A favorite with unsaved text shows in a space that it is not from. Another
// document of that space goes to where the favorite is.
func TestMovingADocumentToTheSpaceOfAFavoriteWithEdits(t *testing.T) {
	a, tt := newTestApp(t)
	a.prefs.NoAutosave = true
	home := a.state.ActiveSpace()
	work := a.state.Add("Work", t.TempDir())
	writeSpaceFiles(t, work, map[string]string{"Plan.md": "# Plan\n"})
	a.toggleFavorite(work, "Plan.md")
	a.openFavorite(space.Favorite{Space: work.ID, Path: "Plan.md"})
	settle(tt)
	draft := a.doc
	caretAtEnd(a, tt)
	tt.Type(" unsaved text")
	a.switchSpace(work.ID)
	settle(tt)
	if a.moveAcross(home.ID, "Journal/Ideas.md", work.ID, "") == "" {
		t.Fatal("not moved")
	}
	a.switchSpace(home.ID)
	settle(tt)
	if a.doc != draft || !draft.hasUnsavedChanges() {
		t.Fatalf("the text is gone: %q", tt.Texts())
	}
}

// The answer about one document leads to the question about another, which
// names that one and is about it.
func TestTwoQuestionsAboutUnsavedText(t *testing.T) {
	for _, answer := range []string{"保存", "不保存"} {
		t.Run(answer, func(t *testing.T) {
			a, tt := newTestApp(t)
			a.prefs.NoAutosave = true
			home := a.state.ActiveSpace()
			work := a.state.Add("Work", t.TempDir())
			writeSpaceFiles(t, work, map[string]string{"Plan.md": "# Plan\n"})
			a.open("Welcome.md")
			settle(tt)
			caretAtEnd(a, tt)
			tt.Type(" home text")
			a.openAnywhere(work.ID, "Plan.md")
			settle(tt)
			caretAtEnd(a, tt)
			tt.Type(" work text")
			settle(tt)

			a.openSystemFile(filepath.Join(home.Root, "Journal", "Ideas.md"))
			settle(tt)
			if !tt.HasText("保存对「Plan」的修改吗？") {
				t.Fatalf("nothing is asked: %q", tt.Texts())
			}
			if err := tt.Click(answer); err != nil {
				t.Fatal(err)
			}
			settle(tt)
			if !tt.HasText("保存对「Welcome」的修改吗？") || tt.HasText("保存对「Plan」的修改吗？") {
				t.Fatalf("the second question is %q", tt.Texts())
			}
			if err := tt.Click("保存"); err != nil {
				t.Fatal(err)
			}
			settle(tt)
			plan, _ := vault.Read(work.Root, "Plan.md")
			welcome, _ := vault.Read(home.Root, "Welcome.md")
			if strings.Contains(plan, "work text") != (answer == "保存") || !strings.Contains(welcome, "home text") || a.unsaved.open {
				t.Errorf("the files have %q and %q, asked again %v", plan, welcome, a.unsaved.open)
			}
		})
	}
}

// Without autosave a save that fails shows the document it is about. The one
// that showed before stays open with its text.
func TestDraftBehindAFailedSave(t *testing.T) {
	a, tt, w := watchApp(t)
	a.prefs.NoAutosave = true
	sp := a.state.ActiveSpace()
	writeSpaceFiles(t, sp, map[string]string{"Other.md": "# Other\n"})
	a.open("Journal/Ideas.md")
	a.togglePin(sp, "Journal/Ideas.md")
	settle(tt)
	caretAtEnd(a, tt)
	tt.Type(" pinned text")
	a.open("Welcome.md")
	settle(tt)
	draft := a.doc
	caretAtEnd(a, tt)
	tt.Type(" unsaved text")
	settle(tt)
	if err := vault.Write(sp.Root, "Journal/Ideas.md", "# Ideas\n\nTheirs.\n"); err != nil {
		t.Fatal(err)
	}
	w.fire(t, a, tt, written("Journal/Ideas.md"))

	a.closeOpen(sp, "Journal/Ideas.md")
	settle(tt)
	if err := tt.Click("保存"); err != nil {
		t.Fatal(err)
	}
	settle(tt)
	if a.doc.rel != "Journal/Ideas.md" || !a.doc.conflict {
		t.Fatalf("%s shows: %q", a.doc.rel, tt.Texts())
	}
	if err := tt.Click("用磁盘上的版本"); err != nil {
		t.Fatal(err)
	}
	a.open("Other.md")
	settle(tt)
	a.open("Welcome.md")
	settle(tt)
	if a.doc != draft || !strings.Contains(a.doc.text(), "unsaved text") {
		t.Fatalf("the text is gone: %q", a.doc.text())
	}
	a.open("Other.md")
	settle(tt)
	if !a.unsaved.open {
		t.Fatal("nothing is asked about it")
	}
	if err := tt.Click("不保存"); err != nil {
		t.Fatal(err)
	}
	settle(tt)
	if a.doc.rel != "Other.md" || a.residentDocument(sp.ID, "Welcome.md") != nil {
		t.Fatalf("%s shows, %d are open", a.doc.rel, len(a.residentDocuments()))
	}
}

// A document that gets pinned while it is not the active pane stays open when
// it leaves the split, as other pinned ones do.
func TestPinningAPaneWithEdits(t *testing.T) {
	for how, leave := range map[string]func(a *App){
		"separated": func(a *App) { a.separateSplit() },
		"closed":    func(a *App) { a.closePane(0) },
	} {
		t.Run(how, func(t *testing.T) {
			a, tt := newTestApp(t)
			a.prefs.NoAutosave = true
			sp := a.state.ActiveSpace()
			a.open("Welcome.md")
			a.openSplit(sp, "Journal/Ideas.md", false, false)
			a.focusPane(0, true)
			settle(tt)
			draft := a.doc
			caretAtEnd(a, tt)
			tt.Type(" unsaved text")
			a.focusPane(1, true)
			settle(tt)
			a.togglePin(sp, "Welcome.md")
			settle(tt)
			leave(a)
			settle(tt)
			if a.split != nil || a.unsaved.open || a.residentDocument(sp.ID, "Welcome.md") != draft || !draft.hasUnsavedChanges() {
				t.Fatalf("split %v, asked %v, %d are open", a.split != nil, a.unsaved.open, len(a.residentDocuments()))
			}
		})
	}
}
