package app

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/egoist/mygo/ui"
)

func TestRevealShortcutKeepsExistingEditorBinding(t *testing.T) {
	a, tt := newTestApp(t)
	// A preferences file written before the reveal command existed.
	key := combo(ui.Cmd|ui.Alt, ui.KeyR)
	a.prefs.Keys = map[string]string{"bold": key.String()}
	a.bindingsChanged()
	a.savePrefs()
	var revealed int
	a.revealFile = func(string) { revealed++ }
	caretAtEnd(a, tt)
	tt.Type("x")
	ed := a.doc.ed
	ed.SetSelection(ed.Len()-1, ed.Len())
	tt.Frame()
	tt.Key(key.Mods, key.Key)
	tt.Frame()
	if revealed != 0 || !ed.CurrentStyle().Bold || a.keyLabel("reveal") != "" {
		t.Fatalf("existing shortcut lost to reveal: bold=%t, reveals=%d, hint=%q", ed.CurrentStyle().Bold, revealed, a.keyLabel("reveal"))
	}
	a.resetKeys("bold")
	tt.Frame()
	tt.Key(key.Mods, key.Key)
	tt.Frame()
	if revealed != 1 || a.keyLabel("reveal") != key.Label() {
		t.Fatalf("freed shortcut did not return to reveal: count=%d, hint=%q", revealed, a.keyLabel("reveal"))
	}
}

func TestRevealShortcutActiveDocumentAndModes(t *testing.T) {
	a, tt := newTestApp(t)
	sp := a.state.ActiveSpace()
	writePage(t, a, "Notes/Spec.md", "# Spec\n\nBody\n")
	writePage(t, a, "Notes/Other.md", "# Other\n\nSecond\n")
	a.open("Notes/Spec.md")
	settle(tt)

	var revealedFiles, openedDirs []string
	a.revealFile = func(p string) { revealedFiles = append(revealedFiles, p) }
	a.openPath = func(p string) { openedDirs = append(openedDirs, p) }

	// Rich editor focused: default Cmd/Ctrl+Alt+R reveals active document.
	caretAtEnd(a, tt)
	tt.Key(ui.Cmd|ui.Alt, ui.KeyR)
	settle(tt)
	wantSpec := filepath.Join(sp.Root, "Notes", "Spec.md")
	if !slices.Equal(revealedFiles, []string{wantSpec}) || len(openedDirs) != 0 {
		t.Fatalf("rich mode reveal = files:%v dirs:%v; want [%q]", revealedFiles, openedDirs, wantSpec)
	}

	// Markdown source mode: shortcut still reveals active document.
	revealedFiles = nil
	a.toggleSource()
	settle(tt)
	tt.Key(ui.Cmd|ui.Alt, ui.KeyR)
	settle(tt)
	if !slices.Equal(revealedFiles, []string{wantSpec}) {
		t.Fatalf("source mode reveal = %v; want [%q]", revealedFiles, wantSpec)
	}
	a.toggleSource()
	settle(tt)

	// Split pane: reveals whichever pane is active.
	revealedFiles = nil
	a.openSplit(sp, "Notes/Other.md", false, false)
	settle(tt)
	tt.Key(ui.Cmd|ui.Alt, ui.KeyR)
	settle(tt)
	wantOther := filepath.Join(sp.Root, "Notes", "Other.md")
	if !slices.Equal(revealedFiles, []string{wantOther}) {
		t.Fatalf("split pane reveal = %v; want [%q]", revealedFiles, wantOther)
	}
	a.closePane(a.split.active)
	settle(tt)

	// External document: reveals real on-disk location outside spaces.
	revealedFiles = nil
	extDir := t.TempDir()
	extPath := filepath.Join(extDir, "External.md")
	if err := os.WriteFile(extPath, []byte("# External\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	wantExt := extPath
	if resolved, err := filepath.EvalSymlinks(extPath); err == nil {
		wantExt = resolved
	}
	a.openSystemFileWithMode(extPath, OpenModeDefault)
	settle(tt)
	tt.Key(ui.Cmd|ui.Alt, ui.KeyR)
	settle(tt)
	if !slices.Equal(revealedFiles, []string{wantExt}) {
		t.Fatalf("external doc reveal = %v; want [%q]", revealedFiles, wantExt)
	}

	// Missing document kept open with unsaved edits (d.missing == true via file
	// watcher): falls back to opening its existing parent folder.
	revealedFiles, openedDirs = nil, nil
	a.switchSpace(sp.ID)
	a.open("Notes/Spec.md")
	settle(tt)
	a.doc.ed.SetSelection(0, 0)
	a.doc.ed.ReplaceText(nil, "Unsaved ")
	if err := os.Remove(wantSpec); err != nil {
		t.Fatal(err)
	}
	a.checkDisk()
	settle(tt)
	if a.doc == nil || !a.doc.missing {
		t.Fatalf("expected dirty removed doc to stay open with missing=true, got doc=%+v", a.doc)
	}
	caretAtEnd(a, tt)
	tt.Key(ui.Cmd|ui.Alt, ui.KeyR)
	settle(tt)
	wantNotesDir := filepath.Join(sp.Root, "Notes")
	if len(revealedFiles) != 0 || !slices.Equal(openedDirs, []string{wantNotesDir}) {
		t.Fatalf("missing doc fallback = files:%v dirs:%v; want dir [%q]", revealedFiles, openedDirs, wantNotesDir)
	}

	// Clean document removed on disk: watcher closes it back to Space Home,
	// so the reveal shortcut opens the active space folder.
	a.useDisk()
	settle(tt)
	revealedFiles, openedDirs = nil, nil
	a.open("Notes/Other.md")
	settle(tt)
	if err := os.Remove(wantOther); err != nil {
		t.Fatal(err)
	}
	a.checkDisk()
	settle(tt)
	if a.doc != nil {
		t.Fatalf("expected clean removed doc to close back to Space Home, got %+v", a.doc)
	}
	tt.Key(ui.Cmd|ui.Alt, ui.KeyR)
	settle(tt)
	if len(revealedFiles) != 0 || !slices.Equal(openedDirs, []string{sp.Root}) {
		t.Fatalf("closed missing doc fallback = files:%v dirs:%v; want space root [%q]", revealedFiles, openedDirs, sp.Root)
	}
}

func TestRevealShortcutSpaceHomeLibraryAndModals(t *testing.T) {
	a, tt := newTestApp(t)
	sp := a.state.ActiveSpace()

	var revealedFiles, openedDirs []string
	a.revealFile = func(p string) { revealedFiles = append(revealedFiles, p) }
	a.openPath = func(p string) { openedDirs = append(openedDirs, p) }

	// Space Home (no open document): reveals active space folder.
	a.openSpaceHome()
	settle(tt)
	if a.doc != nil {
		t.Fatalf("expected nil doc on Space Home, got %+v", a.doc)
	}
	tt.Key(ui.Cmd|ui.Alt, ui.KeyR)
	settle(tt)
	if len(revealedFiles) != 0 || !slices.Equal(openedDirs, []string{sp.Root}) {
		t.Fatalf("space home reveal = files:%v dirs:%v; want dir [%q]", revealedFiles, openedDirs, sp.Root)
	}

	// Command palette exposes space reveal with shortcut when no document is open.
	foundSpaceCmd := false
	var spaceCmd action
	for _, act := range a.actions() {
		if act.title == i18n.RevealInFileManager() && act.hint == a.keyLabel("reveal") {
			foundSpaceCmd = true
			spaceCmd = act
			break
		}
	}
	if !foundSpaceCmd {
		t.Fatalf("palette missing %q with shortcut %q when no doc is open", i18n.RevealInFileManager(), a.keyLabel("reveal"))
	}
	openedDirs = nil
	spaceCmd.run()
	if !slices.Equal(openedDirs, []string{sp.Root}) {
		t.Fatalf("palette space reveal = %v; want [%q]", openedDirs, sp.Root)
	}

	// Library Spaces page reveals active space folder; Plugins and Trash pages do not.
	openedDirs = nil
	a.openLibrary(libSpaces)
	settle(tt)
	tt.Key(ui.Cmd|ui.Alt, ui.KeyR)
	settle(tt)
	if !slices.Equal(openedDirs, []string{sp.Root}) {
		t.Fatalf("library spaces reveal = %v; want [%q]", openedDirs, sp.Root)
	}
	openedDirs = nil
	a.openLibrary(libPlugins)
	settle(tt)
	tt.Key(ui.Cmd|ui.Alt, ui.KeyR)
	settle(tt)
	a.openLibrary(libTrash)
	settle(tt)
	tt.Key(ui.Cmd|ui.Alt, ui.KeyR)
	settle(tt)
	if len(openedDirs) != 0 || len(revealedFiles) != 0 {
		t.Fatalf("non-space library pages should not reveal: files=%v dirs=%v", revealedFiles, openedDirs)
	}
	a.closeLibrary()
	settle(tt)

	// Open a document and verify palette & modals.
	a.open("Welcome.md")
	settle(tt)
	foundDocCmd := false
	for _, act := range a.actions() {
		if act.title == i18n.RevealDocumentInFileManager() && act.hint == a.keyLabel("reveal") {
			foundDocCmd = true
			break
		}
	}
	if !foundDocCmd {
		t.Fatalf("palette missing %q with shortcut %q when doc is open", i18n.RevealDocumentInFileManager(), a.keyLabel("reveal"))
	}

	// More ("⋯") menu shows the reveal shortcut and triggers reveal on click.
	revealedFiles, openedDirs = nil, nil
	if err := tt.Click("更多"); err != nil {
		t.Fatalf("click 更多: %v", err)
	}
	settle(tt)
	if !tt.HasText(i18n.RevealDocumentInFileManager()) || !tt.HasText(a.firstKey("reveal")) {
		t.Fatalf("更多 menu missing reveal label %q or shortcut %q; texts=%q", i18n.RevealDocumentInFileManager(), a.firstKey("reveal"), tt.Texts())
	}
	if a.keyLabel("comments") == "" && tt.HasText("命令栏「添加书签」") {
		t.Fatalf("更多 menu gives the comments the key of the bookmarks: %q", tt.Texts())
	}
	if err := tt.Click(i18n.RevealDocumentInFileManager()); err != nil {
		t.Fatalf("click reveal in 更多 menu: %v", err)
	}
	settle(tt)
	wantWelcome := filepath.Join(sp.Root, "Welcome.md")
	if !slices.Equal(revealedFiles, []string{wantWelcome}) {
		t.Fatalf("更多 menu reveal click = %v; want [%q]", revealedFiles, wantWelcome)
	}

	// Settings modal blocks reveal shortcut.
	revealedFiles, openedDirs = nil, nil
	a.openSettings(tabGeneral)
	settle(tt)
	tt.Key(ui.Cmd|ui.Alt, ui.KeyR)
	settle(tt)
	a.settingsOpen = false
	settle(tt)

	// Command palette modal blocks reveal shortcut.
	a.openPalette()
	settle(tt)
	tt.Key(ui.Cmd|ui.Alt, ui.KeyR)
	settle(tt)
	a.palette.open = false
	settle(tt)

	// Inline rename blocks reveal shortcut.
	a.renaming = "Welcome.md"
	settle(tt)
	tt.Key(ui.Cmd|ui.Alt, ui.KeyR)
	settle(tt)
	a.renaming = ""
	settle(tt)

	if len(revealedFiles) != 0 || len(openedDirs) != 0 {
		t.Fatalf("modals/rename must block reveal shortcut: files=%v dirs=%v", revealedFiles, openedDirs)
	}
}

func TestRevealShortcutSidebarFolderAndFavoriteFocus(t *testing.T) {
	a, tt := newTestApp(t)
	a.state.Favorites = nil
	sp := a.state.ActiveSpace()
	if err := vault.Write(sp.Root, "Note.md", "# Note\n\nBody\n"); err != nil {
		t.Fatal(err)
	}
	a.refreshTree()
	a.open("Welcome.md")
	settle(tt)

	var revealedFiles []string
	a.revealFile = func(p string) { revealedFiles = append(revealedFiles, p) }

	// Clicking folder "Journal" focuses it; Cmd/Ctrl+Alt+R reveals that folder
	// instead of the open Welcome.md document.
	if err := tt.Click("Journal"); err != nil {
		t.Fatal(err)
	}
	settle(tt)
	tt.Key(ui.Cmd|ui.Alt, ui.KeyR)
	settle(tt)
	wantJournal := filepath.Join(sp.Root, "Journal")
	if !slices.Equal(revealedFiles, []string{wantJournal}) {
		t.Fatalf("focused sidebar folder reveal = %v; want [%q]", revealedFiles, wantJournal)
	}

	// Multi-selection in sidebar reveals every picked top-level item.
	revealedFiles = nil
	a.pickRow(sp, "Journal", false)
	a.pickRow(sp, "Note.md", false)
	settle(tt)
	tt.Key(ui.Cmd|ui.Alt, ui.KeyR)
	settle(tt)
	wantNote := filepath.Join(sp.Root, "Note.md")
	if len(revealedFiles) < 2 || !slices.Contains(revealedFiles, wantJournal) || !slices.Contains(revealedFiles, wantNote) {
		t.Fatalf("multi-selected sidebar reveal = %v; want both %q and %q", revealedFiles, wantJournal, wantNote)
	}
	a.clearPicks("")
	settle(tt)

	// Rebinding "reveal" takes effect immediately on focused sidebar rows too.
	custom := editor.Combo{Mods: ui.Cmd | ui.Shift, Key: ui.KeyK}
	if !a.rebind("reveal", &custom) {
		t.Fatal("rebind reveal refused")
	}
	settle(tt)
	revealedFiles = nil
	if err := tt.Click("Journal"); err != nil {
		t.Fatal(err)
	}
	settle(tt)
	tt.Key(ui.Cmd|ui.Alt, ui.KeyR)
	settle(tt)
	if len(revealedFiles) != 0 {
		t.Fatalf("old key still revealed sidebar folder after rebind: %v", revealedFiles)
	}
	tt.Key(ui.Cmd|ui.Shift, ui.KeyK)
	settle(tt)
	if !slices.Equal(revealedFiles, []string{wantJournal}) {
		t.Fatalf("rebound key did not reveal sidebar folder: %v; want [%q]", revealedFiles, wantJournal)
	}
	a.resetKeys("reveal")
	settle(tt)

	// Focused favorite tile reveals the favorite document.
	a.toggleFavorite(sp, "Note.md")
	settle(tt)
	if err := tt.Focus("Note"); err != nil {
		t.Fatal(err)
	}
	settle(tt)
	revealedFiles = nil
	tt.Key(ui.Cmd|ui.Alt, ui.KeyR)
	settle(tt)
	if !slices.Equal(revealedFiles, []string{wantNote}) {
		t.Fatalf("focused favorite tile reveal = %v; want [%q]", revealedFiles, wantNote)
	}
}

func TestRevealShortcutDetachedWindowAndSettingsRebind(t *testing.T) {
	t.Cleanup(func() { i18n.SetLanguage("zh-Hans") })
	a, tt := newTestApp(t)
	sp := a.state.ActiveSpace()
	writePage(t, a, "Guide.md", "# Guide\n\nMain window doc\n")
	writePage(t, a, "Side.md", "# Side\n\nDetached window doc\n")

	var made []*fakeWindow
	a.newWindow = func(title string, view func(), close func() bool) windowHandle {
		w := &fakeWindow{title: title, view: view, close: close}
		made = append(made, w)
		return w
	}

	var revealedFiles []string
	a.revealFile = func(p string) { revealedFiles = append(revealedFiles, p) }

	a.open("Side.md")
	settle(tt)
	a.openInWindow(sp, "Side.md")
	a.open("Guide.md")
	settle(tt)

	wt := ui.NewTester(made[0].view, 900, 640)
	settle(wt)
	wt.Key(ui.Cmd|ui.Alt, ui.KeyR)
	settle(wt)
	wantSide := filepath.Join(sp.Root, "Side.md")
	if !slices.Equal(revealedFiles, []string{wantSide}) {
		t.Fatalf("detached window reveal = %v; want [%q]", revealedFiles, wantSide)
	}

	// Settings › Shortcuts displays platform-appropriate label in zh-Hans & en
	// and supports interactive rebinding + persistence + unbinding.
	a.openSettings(tabShortcuts)
	settle(tt)
	if !tt.HasText(i18n.RevealInFileManager()) {
		t.Fatalf("Settings › Shortcuts missing platform label %q", i18n.RevealInFileManager())
	}
	a.prefs.Language = "en"
	a.applyLanguage()
	a.openSettings(tabShortcuts)
	a.shortcutQuery = i18n.RevealInFileManager()
	a.modelChanged()
	settle(tt)
	if !tt.HasText(i18n.RevealInFileManager()) {
		t.Fatalf("Settings › Shortcuts missing English label %q", i18n.RevealInFileManager())
	}
	a.prefs.Language = "zh-Hans"
	a.applyLanguage()
	a.openSettings(tabShortcuts)
	a.shortcutQuery = i18n.RevealInFileManager()
	a.modelChanged()
	settle(tt)

	if err := tt.Click(i18n.T("更改快捷键：") + i18n.RevealInFileManager()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	tt.Key(ui.Cmd|ui.Shift, ui.KeyK)
	tt.Frame()
	wantLabel := (editor.Combo{Mods: ui.Cmd | ui.Shift, Key: ui.KeyK}).Label()
	if got := a.keyLabel("reveal"); got != wantLabel {
		t.Fatalf("recorded reveal shortcut = %q; want %q", got, wantLabel)
	}
	b, err := New(a.cfg)
	if err != nil || b.prefs.Keys["reveal"] != "Cmd+Shift+K" {
		t.Fatalf("persisted reveal shortcut = %q, err=%v; want Cmd+Shift+K", b.prefs.Keys["reveal"], err)
	}

	// Unbinding disables the shortcut cleanly.
	a.settingsOpen = false
	settle(tt)
	if !a.rebind("reveal", nil) {
		t.Fatal("unbinding reveal failed")
	}
	settle(tt)
	revealedFiles = nil
	tt.Key(ui.Cmd|ui.Shift, ui.KeyK)
	tt.Key(ui.Cmd|ui.Alt, ui.KeyR)
	settle(tt)
	if len(revealedFiles) != 0 {
		t.Fatalf("unbound reveal still fired: %v", revealedFiles)
	}
}

// F7 goes through changes unless the user has given it to something else.
func TestChangeKeysKeepExistingBindings(t *testing.T) {
	a, tt := newTestApp(t)
	a.prefs.Keys = map[string]string{"bold": "F7"}
	a.bindingsChanged()
	a.savePrefs()
	caretAtEnd(a, tt)
	tt.Type("x")
	ed := a.doc.ed
	ed.SetSelection(ed.Len()-1, ed.Len())
	tt.Frame()
	tt.Key(0, ui.KeyF7)
	tt.Frame()
	if !ed.CurrentStyle().Bold || a.keyLabel("change-next") != "" || a.keyLabel("change-prev") == "" {
		t.Fatalf("bold %v, next %q, previous %q", ed.CurrentStyle().Bold, a.keyLabel("change-next"), a.keyLabel("change-prev"))
	}
	a.resetKeys("bold")
	if a.keyLabel("change-next") == "" {
		t.Fatal("expected F7 to go through changes again")
	}
}
