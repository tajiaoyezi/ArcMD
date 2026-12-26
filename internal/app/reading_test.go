package app

import (
	"strings"
	"testing"

	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/prefs"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/Ciao1019/ArcMD/internal/whiteboard"
	"github.com/egoist/mygo/ui"
)

func TestReadingSettingsAndToolbarLock(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Frame()
	a.openSettings(tabAppearance)
	scrollSettingsTo(t, tt, "增大正文字号")
	if err := tt.Click("增大正文字号"); err != nil {
		t.Fatal(err)
	}
	if a.prefs.ReadingSize() != 17 {
		t.Fatal("font size")
	}
	scrollSettingsTo(t, tt, "增大行距")
	if err := tt.Click("增大行距"); err != nil {
		t.Fatal(err)
	}
	// Verify scrolling and clicking still work when the settings viewport is shorter.
	tt.Resize(960, 520)
	scrollSettingsTo(t, tt, "减小正文字号")
	if err := tt.Click("减小正文字号"); err != nil {
		t.Fatal(err)
	}
	scrollSettingsTo(t, tt, "增大正文字号")
	if err := tt.Click("增大正文字号"); err != nil {
		t.Fatal(err)
	}
	tt.Resize(1200, 760)
	p, err := (prefs.Store{Path: a.prefStore.Path}).Load()
	if err != nil || p.FontSize != 17 || p.LineHeight != a.prefs.LineHeight {
		t.Fatal("preferences not saved", p, err)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if err := tt.Click("编辑中，点击设为只读"); err != nil {
		t.Fatal(err)
	}
	if !a.doc.ed.ReadOnly {
		t.Fatal("not locked")
	}
	if err := tt.Click("只读，点击恢复编辑"); err != nil {
		t.Fatal(err)
	}
	if a.doc.ed.ReadOnly {
		t.Fatal("not unlocked")
	}
}

func TestReadingLockSurvivesSwitchAndRestart(t *testing.T) {
	a, tt := newTestApp(t)
	const rel, raw = "Notes.md", "# Notes\r\n\r\nKeep these bytes"
	if err := vault.Write(root(a), rel, raw); err != nil {
		t.Fatal(err)
	}
	a.refreshTree()
	a.open(rel)
	tt.Frame()
	if err := tt.Click("编辑中，点击设为只读"); err != nil {
		t.Fatal(err)
	}
	locked := a.doc
	if !locked.ed.ReadOnly || locked.dirty() {
		t.Fatal("locking should leave the document clean")
	}
	a.open("Welcome.md")
	tt.Frame()
	if a.doc.ed.ReadOnly {
		t.Fatal("a different document inherited the lock")
	}
	a.open(rel)
	tt.Frame()
	if a.doc == locked || !a.doc.ed.ReadOnly {
		t.Fatal("a fresh editor should restore the lock even at the top of the page")
	}
	reopened, err := New(a.cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(reopened.closePlugins)
	if reopened.doc == nil || reopened.doc.rel != rel || !reopened.doc.ed.ReadOnly {
		t.Fatal("startup did not restore the locked document")
	}
	tt = ui.NewTester(reopened.View, 1200, 760)
	tt.SetLocale("zh-Hans")
	focusDocument(reopened, tt)
	tt.Type("blocked")
	tt.Frame()
	if reopened.doc.dirty() {
		t.Fatal("restored lock allowed typing")
	}
	tt.Key(ui.Cmd|ui.Shift, ui.KeyM)
	tt.Frame()
	if err := tt.Click("解除只读"); err != nil {
		t.Fatal(err)
	}
	again, err := New(a.cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(again.closePlugins)
	if again.doc == nil || again.doc.rel != rel || again.doc.ed.ReadOnly {
		t.Fatal("unlocking in source mode did not persist immediately")
	}
	if got, err := vault.Read(root(a), rel); err != nil || got != raw {
		t.Fatalf("lock changes modified the file: %q, %v", got, err)
	}
}

func TestReadingLockFromCommandBarRestoresOnlyItsPane(t *testing.T) {
	a, tt := splitTestApp(t)
	a.focusPane(1, true)
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Type("锁定文档")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	reopened, err := New(a.cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(reopened.closePlugins)
	if reopened.split == nil || len(reopened.split.panes) != 2 {
		t.Fatal("split not restored")
	}
	left, right := reopened.split.panes[0].doc, reopened.split.panes[1].doc
	if left == nil || right == nil || left.ed.ReadOnly || !right.ed.ReadOnly {
		t.Fatal("the command should lock only the active pane's document")
	}
}

func TestClosedReadingLockSkipsBatchEdits(t *testing.T) {
	a, tt := newTestApp(t)
	const raw = "# Notes\n\noriginal text #before\n"
	for _, rel := range []string{"Locked.md", "Editable.md"} {
		if err := vault.Write(root(a), rel, raw); err != nil {
			t.Fatal(err)
		}
	}
	a.refreshTree()
	a.open("Locked.md")
	a.setDocumentReadOnly(a.doc, true)
	a.open("Editable.md")
	a.refreshSearch()
	tt.Frame()
	sp := a.state.ActiveSpace()
	if a.residentDocument(sp.ID, "Locked.md") != nil {
		t.Fatal("test requires a closed document")
	}
	a.replace = replaceState{find: "original", with: "updated"}
	a.replaceEverywhere()
	a.renameTag("before", "after")
	if got := a.doc.ed.Text(); !strings.Contains(got, "updated text #after") {
		t.Fatalf("batch edits missed the unlocked document: %q", got)
	}
	if err := a.appendDeskEntry(sp, "Locked.md", "capture", "\n\n"); err == nil {
		t.Fatal("quick capture appended to a locked document")
	}
	if got, err := vault.Read(root(a), "Locked.md"); err != nil || got != raw {
		t.Fatalf("closed locked document was changed: %q, %v", got, err)
	}
}

func TestWhiteboardReadingLockSurvivesSwitch(t *testing.T) {
	a, tt := newTestApp(t)
	a.newWhiteboard("")
	tt.Frame()
	rel := a.doc.rel
	if err := tt.Click("编辑中，点击设为只读"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.doc.board.ReadOnly {
		t.Fatal("the mounted board did not lock")
	}
	a.open("Welcome.md")
	scene := whiteboard.NewScene()
	scene.Elements = append(scene.Elements, whiteboard.NewElement(whiteboard.KindEllipse, 20, 40, 60, 80))
	if rev := a.saveWhiteboardFor(a.doc, rel, scene, 0); rev != 0 {
		t.Fatal("an embedded view overwrote a locked whiteboard")
	}
	a.open(rel)
	tt.Frame()
	if !a.doc.board.ReadOnly || len(a.doc.board.Scene.Elements) != 0 {
		t.Fatal("the reopened board should be locked and unchanged")
	}
	if err := tt.Click("只读，点击恢复编辑"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.doc.board.ReadOnly {
		t.Fatal("the board did not unlock")
	}
}

func TestWikiPreviewUsesUnsavedTarget(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Frame()
	doc := editor.ImportMarkdown("# Target\n\nSaved text")
	data, _ := doc.Encode()
	if err := vault.Write(root(a), "Target.arcmd", data); err != nil {
		t.Fatal(err)
	}
	a.refreshTree()
	from := a.doc
	a.open("Target.arcmd")
	a.doc.ed.ReplaceText(nil, "Unsaved ")
	p := a.previewWikiFor(from, "Target")
	if p.Missing || p.Text == "" || p.Title != "Target" {
		t.Fatal(p)
	}
	if p.Text[:8] != "Unsaved " {
		t.Fatal("preview missed live text", p.Text)
	}
	missing := a.previewWikiFor(from, "Does not exist")
	if !missing.Missing {
		t.Fatal("missing state")
	}
}
