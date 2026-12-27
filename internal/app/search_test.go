package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/egoist/mygo/ui"
)

func TestSearchSkipsHeadingNumberingMetadata(t *testing.T) {
	for _, tc := range []struct{ entry, userValue string }{
		{"arcmd-heading-numbering: true", ""},
		{`"arcmd-heading-numbering": true # sections`, ""},
		{"'arcmd-heading-numbering': 'FALSE'", ""},
		{"arcmd-heading-numbering: legacy-field-value", "legacy-field-value"},
	} {
		t.Run(tc.entry, func(t *testing.T) {
			body := "---\n" + tc.entry + "\nproject: ArcMD\npublished: true\n---\n\n# Chapters\n"
			regular, err := extractText("Chapters.md", body)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "Chapters.md")
			if err := os.WriteFile(path, []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
			streamed, err := extractLargeMarkdownFile(path)
			if err != nil {
				t.Fatal(err)
			}
			for method, text := range map[string]string{"regular": regular.Text, "streamed": streamed.Text} {
				if strings.Count(text, "true") != 1 || strings.Contains(text, "FALSE") ||
					!strings.Contains(text, "Chapters") || !strings.Contains(text, "ArcMD") ||
					(tc.userValue != "" && !strings.Contains(text, tc.userValue)) {
					t.Errorf("%s extracted %q", method, text)
				}
			}
		})
	}
}

// typeQuery opens the command bar and types q into it.
func typeQuery(a *App, tt *ui.Tester, q string) {
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Frame()
	a.palette.query = q
	a.modelChanged()
	tt.Frame()
}

// addSpace adds a space holding the documents, markdown by path.
func addSpace(t *testing.T, a *App, name string, docs map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for rel, md := range docs {
		if err := writeNative(dir, rel, md); err != nil {
			t.Fatal(err)
		}
	}
	return a.state.Add(name, dir).ID
}

func kinds(res []action) []string {
	var out []string
	for _, r := range res {
		out = append(out, r.kind+":"+r.title)
	}
	return out
}

// Before typing, the bar lists the documents last shown.
func TestPaletteRecents(t *testing.T) {
	a, tt := newTestApp(t)
	a.open("Journal/Ideas.md")
	a.open("Welcome.md")
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Frame()
	res := a.results()
	if len(res) == 0 || res[0].kind != "最近" || res[0].title != "Ideas" {
		t.Fatalf("results = %v", kinds(res))
	}
	for _, r := range res {
		if r.kind == "最近" && r.title == "Welcome" {
			t.Error("the open document listed as recent")
		}
	}
	if !tt.HasText("最近") || !tt.HasText("Journal") {
		t.Errorf("recent row not shown: %q", tt.Texts())
	}
}

// Documents of every space are found by name, and open in their space.
func TestPaletteFindsOtherSpaces(t *testing.T) {
	a, tt := newTestApp(t)
	id := addSpace(t, a, "Work", map[string]string{"Trips/Travel Plan.md": "# Travel Plan\n\nPack light."})
	typeQuery(a, tt, "travel")
	res := a.results()
	if len(res) == 0 || res[0].title != "Travel Plan" || res[0].hint != "Work / Trips" {
		t.Fatalf("results = %v, hint %q", kinds(res), res[0].hint)
	}
	tt.Key(0, ui.KeyEnter)
	if a.state.ActiveSpace().ID != id || a.doc == nil || a.doc.rel != "Trips/Travel Plan.md" {
		t.Fatalf("not opened in its space: %+v", a.doc)
	}
}

// Text inside documents is found, in every space, and opens with the find
// box on it.
func TestPaletteFindsText(t *testing.T) {
	a, tt := newTestApp(t)
	id := addSpace(t, a, "Work", map[string]string{"Plan.md": "# Plan\n\nThe harbor opens at dawn."})
	typeQuery(a, tt, "harbor")
	res := a.results()
	if len(res) != 1 || res[0].kind != "内容" || res[0].title != "Plan" || res[0].snippet != "The harbor opens at dawn." {
		t.Fatalf("results = %v", kinds(res))
	}
	if !tt.HasText("内容") || !tt.HasText("The harbor opens at dawn.") {
		t.Errorf("hit not shown: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	if a.state.ActiveSpace().ID != id || a.doc == nil || a.doc.rel != "Plan.md" {
		t.Fatalf("hit not opened: %+v", a.doc)
	}
	if q, open := a.doc.ed.FindQuery(); !open || q != "harbor" {
		t.Errorf("find box %v on %q", open, q)
	}
	tt.Frame()
	if !tt.HasText("1/1") {
		t.Errorf("match count not shown: %q", tt.Texts())
	}
}

// A document deep in folders with long names keeps its name in the row, found by
// it or by its text.
func TestPaletteNamesADeepDocument(t *testing.T) {
	a, tt := newTestApp(t)
	folder := strings.Repeat("A folder with quite a long name/", 6)
	addSpace(t, a, "Work", map[string]string{folder + "Travel Plan.md": "# Travel Plan\n\nThe harbor opens at dawn."})
	for _, q := range []string{"travel plan", "harbor"} {
		typeQuery(a, tt, q)
		row, _ := tt.Find("Travel Plan")
		if where, ok := tt.Find(a.results()[0].hint); !ok || where.X < row.X+row.W/3 {
			t.Errorf("%q: the folders are at %v in a row at %v", q, where, row)
		}
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
	}
}

// The open document is searched as it is, unsaved edits included, and a
// document listed by its name is not listed again for its text.
func TestPaletteSearchesLiveText(t *testing.T) {
	a, tt := newTestApp(t)
	a.doc.ed.SetSelection(0, 0)
	a.doc.ed.ReplaceText(nil, "zebra ")
	typeQuery(a, tt, "zebra")
	res := a.results()
	if len(res) != 1 || res[0].kind != "内容" || res[0].title != "Welcome" {
		t.Fatalf("unsaved text not found: %v", kinds(res))
	}
	typeQuery(a, tt, "ideas")
	for _, r := range a.results() {
		if r.kind == "内容" && r.title == "Ideas" {
			t.Errorf("Ideas listed twice: %v", kinds(a.results()))
		}
	}
	// One ASCII letter is too little to search text for.
	typeQuery(a, tt, "z")
	for _, r := range a.results() {
		if r.kind == "内容" {
			t.Errorf("text searched for one letter: %v", kinds(a.results()))
		}
	}
}

// A document changed on disk is found by its new text the next time the
// bar opens.
func TestPaletteIndexRefreshes(t *testing.T) {
	a, tt := newTestApp(t)
	typeQuery(a, tt, "lighthouse")
	if len(a.results()) != 0 {
		t.Fatal("found before written")
	}
	tt.Key(0, ui.KeyEscape)
	writeElsewhere(t, a, "Journal/Ideas.md", "# Ideas\n\nA lighthouse at the end.")
	typeQuery(a, tt, "lighthouse")
	res := a.results()
	if len(res) != 1 || res[0].title != "Ideas" || !strings.Contains(res[0].snippet, "lighthouse") {
		t.Errorf("results = %v", kinds(res))
	}
}

func TestAllCommandsShortcut(t *testing.T) {
	a, tt := newTestApp(t)
	a.open("Welcome.md")
	tt.Frame()
	tt.Key(ui.Cmd|ui.Shift, ui.KeyP)
	tt.Frame()
	if !a.palette.open || a.palette.query != ">" || len(a.results()) <= paletteLimit {
		t.Fatal("expected the full command list")
	}
	tt.Type("标题编号")
	if a.palette.query != ">标题编号" || !tt.HasText("开启标题编号") {
		t.Fatalf("typing should preserve the prefix, got %q", a.palette.query)
	}
	tt.Key(0, ui.KeyEnter)
	if a.palette.open || !a.doc.ed.Doc.HeadingNumbering {
		t.Fatal("Enter did not run the filtered command")
	}
	for _, k := range []ui.Key{ui.KeyK, ui.KeyL, ui.KeyP} {
		tt.Key(ui.Cmd, k)
		if !a.palette.open || a.palette.query != "" {
			t.Fatalf("regular palette changed for %v", k)
		}
		tt.Key(0, ui.KeyEscape)
	}
}

// A modifier on its own is the start of a shortcut and not one to refuse.
func TestRecordingWaitsWhileOnlyModifiersAreHeld(t *testing.T) {
	a, tt := newTestApp(t)
	a.openSettings(tabShortcuts)
	tt.Advance(300 * time.Millisecond)
	if err := tt.Click("更改快捷键：显示所有命令"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.CodeDown(ui.Cmd, ui.CodeSuperLeft)
	tt.CodeDown(ui.Cmd|ui.Shift, ui.CodeShiftLeft)
	if tt.HasText("快捷键需要包含") {
		t.Error("holding the modifiers of a shortcut already refuses it")
	}
	key := combo(ui.Cmd|ui.Shift, ui.KeyJ)
	tt.Key(key.Mods, key.Key)
	tt.Frame()
	if got := a.keyLabel("all-commands"); got != key.Label() {
		t.Errorf("the recorded shortcut is %q, want %q", got, key.Label())
	}
}

func TestAllCommandsShortcutSettings(t *testing.T) {
	a, tt := newTestApp(t)
	a.openSettings(tabShortcuts)
	tt.Advance(300 * time.Millisecond)
	bar, okBar := tt.Find("更改快捷键：命令栏")
	all, okAll := tt.Find("更改快捷键：显示所有命令")
	next, okNext := tt.Find("更改快捷键：新建文档")
	if !okBar || !okAll || !okNext || !(bar.Y < all.Y && all.Y < next.Y) {
		t.Fatal("All Commands should be between Command Bar and New Document")
	}
	if err := tt.Click("更改快捷键：显示所有命令"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	key := combo(ui.Cmd|ui.Shift, ui.KeyJ)
	tt.Key(key.Mods, key.Key)
	tt.Frame()
	if a.keyLabel("all-commands") != key.Label() || a.palette.open {
		t.Fatal("recording should update the binding without opening the palette")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(300 * time.Millisecond)
	tt.Key(ui.Cmd|ui.Shift, ui.KeyP)
	if a.palette.open {
		t.Fatal("previous shortcut still active")
	}
	tt.Key(key.Mods, key.Key)
	if !a.palette.open || a.palette.query != ">" {
		t.Fatal("custom shortcut did not open command mode")
	}
	tt.Key(0, ui.KeyEscape)
	if !a.rebind("all-commands", nil) || a.keyLabel("all-commands") != "" {
		t.Fatal("failed to clear shortcut")
	}
	a.resetKeys("all-commands")
	if a.keyLabel("all-commands") != combo(ui.Cmd|ui.Shift, ui.KeyP).Label() {
		t.Fatal("failed to restore shortcut")
	}
}

func TestAllCommandsShortcutRespectsExistingBinding(t *testing.T) {
	a, tt := newTestApp(t)
	key := combo(ui.Cmd|ui.Shift, ui.KeyP)
	a.prefs.Keys = map[string]string{"palette": key.String()}
	a.bindingsChanged()
	tt.Frame()
	tt.Key(key.Mods, key.Key)
	if !a.palette.open || a.palette.query != "" || a.keyLabel("all-commands") != "" {
		t.Fatal("new default overrode an existing binding")
	}
	tt.Key(0, ui.KeyEscape)
	a.resetKeys("palette")
	tt.Frame()
	tt.Key(key.Mods, key.Key)
	if !a.palette.open || a.palette.query != ">" {
		t.Fatal("freed shortcut did not return to All Commands")
	}
}

func TestAllCommandsLabels(t *testing.T) {
	for _, tc := range []struct{ lang, button, action string }{
		{"zh-Hans", "所有命令", "显示所有命令"},
		{"zh-Hant", "所有命令", "顯示所有命令"},
		{"en", "All commands", "Show All Commands"},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			a, tt := newTestApp(t)
			t.Cleanup(func() { i18n.SetLanguage("zh-Hans") })
			i18n.SetLanguage(tc.lang)
			b, ok := bindingOf("all-commands")
			if !ok || bindingLabel(b) != tc.action {
				t.Fatalf("shortcut label = %q, want %q", bindingLabel(b), tc.action)
			}
			tt.Key(ui.Cmd, ui.KeyK)
			tt.Advance(300 * time.Millisecond)
			if err := tt.Hover(tc.button); err != nil {
				t.Fatal(err)
			}
			tt.Advance(800 * time.Millisecond)
			if !tt.HasText(a.withKey(tc.action, "all-commands")) {
				t.Fatalf("missing tooltip for %q", tc.action)
			}
		})
	}
}

func TestPaletteCommandSpacing(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Advance(300 * time.Millisecond)
	tt.Type(">")
	tt.Advance(300 * time.Millisecond)
	caret, active := tt.TextCaret()
	hint, found := tt.Find("输入关键词筛选命令")
	if gap := hint.X - caret.X; !active || !found || gap < 1 || gap > 5 {
		t.Fatalf("command hint gap = %.1f, caret=%+v hint=%+v", gap, caret, hint)
	}
	tt.Type("标题")
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Key(ui.Cmd, ui.KeyC)
	if text := tt.Clipboard(); text != ">标题" || a.palette.query != text {
		t.Fatalf("spacing changed text: clipboard=%q query=%q", text, a.palette.query)
	}
}

func TestPaletteCommandEntry(t *testing.T) {
	a, tt := newTestApp(t)
	a.open("Welcome.md")
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Advance(200 * time.Millisecond)
	if err := tt.Click("所有命令"); err != nil {
		t.Fatal(err)
	}
	if a.palette.query != ">" || !tt.HasText("输入关键词筛选命令") || tt.HasText("所有命令") {
		t.Fatalf("command entry: %q, %v", a.palette.query, tt.Texts())
	}
	tt.Compose("biao", 4)
	if tt.HasText("输入关键词筛选命令") {
		t.Fatal("command hint overlaps composition")
	}
	tt.Type("标题编号")
	if a.palette.query != ">标题编号" || !tt.HasText("开启标题编号") {
		t.Fatalf("lost focus or prefix after click: %q", a.palette.query)
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Key(0, ui.KeyBackspace)
	if !tt.HasText("所有命令") {
		t.Fatal("clearing the field did not restore the entry")
	}
}

func TestPaletteCommandEntryExcludesPickers(t *testing.T) {
	for _, picker := range []string{"bookmarks", "split"} {
		t.Run(picker, func(t *testing.T) {
			a, tt := newTestApp(t)
			if picker == "bookmarks" {
				a.openBookmarks()
			} else {
				a.openPalette()
				a.palette.pane = &splitPane{}
			}
			tt.Frame()
			if tt.HasText("所有命令") {
				t.Fatal("command entry visible in picker")
			}
			tt.Type(">")
			if tt.HasText("输入关键词筛选命令") {
				t.Fatal("command hint visible in picker")
			}
		})
	}
}

func TestPaletteLiteralPunctuation(t *testing.T) {
	a, tt := newTestApp(t)
	addSpace(t, a, "Books", map[string]string{"》读书笔记.md": "# Books", "＞读书笔记.md": "# Notes"})
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Advance(200 * time.Millisecond)
	for _, title := range []string{"》读书笔记", "＞读书笔记"} {
		tt.Key(ui.Cmd, ui.KeyA)
		tt.Type(title)
		got := a.results()
		if len(got) == 0 || got[0].kind != "文档" || got[0].title != title || tt.HasText("所有命令") {
			t.Fatalf("literal search for %q: %v", title, kinds(got))
		}
	}
}

func TestPaletteBrowseCommands(t *testing.T) {
	a, tt := newTestApp(t)
	addSpace(t, a, "Work", map[string]string{"标题编号.md": "# 标题编号", "Other.md": "标题编号"})
	a.open("Welcome.md")
	tt.Resize(900, 360)
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Advance(150 * time.Millisecond)
	if got := len(a.results()); got != paletteLimit {
		t.Fatalf("idle results = %d", got)
	}
	tt.Type(">")
	all := a.results()
	want := 0
	for _, act := range a.actions() {
		if act.kind == "命令" || act.kind == "插件" {
			if want >= len(all) || all[want].title != act.title || all[want].hint != act.hint || all[want].kind != act.kind {
				t.Fatalf("command %d should be %q with hint %q", want, act.title, act.hint)
			}
			want++
		}
	}
	if len(all) != want || want <= paletteLimit {
		t.Fatalf("got %d commands, want all %d", len(all), want)
	}
	first, ok := tt.Find(all[0].title)
	if !ok {
		t.Fatal("missing first command")
	}
	tt.Scroll(first.Center(), 0, 100000)
	tt.Advance(300 * time.Millisecond)
	last := all[len(all)-1].title
	if r, ok := tt.Find(last); !ok || r.H < 28 || r.Y < 0 || r.Y+r.H > 360 {
		t.Fatalf("cannot scroll to final command %q: %+v", last, r)
	}
	for range paletteLimit + 3 {
		tt.Key(0, ui.KeyDown)
	}
	tt.Key(0, ui.KeyUp)
	if a.palette.index != paletteLimit+2 {
		t.Fatalf("selected index = %d", a.palette.index)
	}
	title := all[a.palette.index].title
	if r, ok := tt.Find(title); !ok || r.H < 28 || r.Y < 0 || r.Y+r.H > 360 {
		t.Fatalf("selected command %q out of view: %+v", title, r)
	}
	tt.Type(" 标题编号")
	if got := a.results(); len(got) != 1 || got[0].title != "开启标题编号" || a.palette.index != 0 {
		t.Fatalf("filtered results = %v, index = %d", kinds(got), a.palette.index)
	}
	tt.Key(0, ui.KeyEnter)
	if a.palette.open || !a.doc.ed.Doc.HeadingNumbering {
		t.Fatal("Enter did not run the heading numbering command")
	}
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Advance(150 * time.Millisecond)
	tt.Type(">")
	tt.Key(0, ui.KeyBackspace)
	if got := a.results(); len(got) != paletteLimit || a.palette.query != "" {
		t.Fatalf("backspace did not restore idle results: %v", kinds(got))
	}
	tt.Type("标题编号")
	if !tt.HasText("文档") || !tt.HasText("内容") {
		t.Fatalf("regular search lost document or content hits: %v", kinds(a.results()))
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type(">")
	tt.Key(0, ui.KeyEscape)
	if a.palette.open {
		t.Fatal("Escape did not close the command bar")
	}
}

// TestPaletteSnapshot renders the idle bar, text hits and command browser.
func TestPaletteSnapshot(t *testing.T) {
	dir := snapshotDir(t, "set ARCMD_SNAPSHOT to render the command bar")
	for _, name := range []string{"idle", "text", "commands"} {
		t.Run(name, func(t *testing.T) {
			a, tt := newTestApp(t)
			addSpace(t, a, "Work", map[string]string{
				"Plan.md":       "# Plan\n\nThe folders open at dawn, and the harbor is quiet.",
				"Notes/Ship.md": "# Ship\n\nFolders of letters, folders of maps.",
			})
			a.open("Journal/Ideas.md")
			a.open("Welcome.md")
			switch name {
			case "commands":
				tt.Key(ui.Cmd|ui.Shift, ui.KeyP)
			case "text":
				typeQuery(a, tt, "folders")
			default:
				typeQuery(a, tt, "")
			}
			if name == "commands" || name == "idle" {
				tt.Advance(300 * time.Millisecond)
			}
			for range 3 {
				tt.Frame()
			}
			savePNG(t, filepath.Join(dir, "palette-"+name+".png"), tt)
			if name == "commands" {
				tt.SetScale(2)
				savePNG(t, filepath.Join(dir, "palette-prefix-2x.png"), tt)
				tt.Type("标题")
				tt.Advance(200 * time.Millisecond)
				savePNG(t, filepath.Join(dir, "palette-filter-2x.png"), tt)
			}
			if name == "idle" {
				tt.SetScale(2)
				tt.Frame()
				if err := tt.Hover("所有命令"); err != nil {
					t.Fatal(err)
				}
				tt.Advance(800 * time.Millisecond)
				savePNG(t, filepath.Join(dir, "palette-entry-2x.png"), tt)
			}
		})
	}
}

func TestAsyncPaletteRefreshAndHistoryMicroGlide(t *testing.T) {
	a, tt := newTestApp(t)
	workID := addSpace(t, a, "Work", map[string]string{
		"Roadmap.md": "# Roadmap\n\nInitial plan.",
	})
	workSpace := a.state.Get(workID)
	if workSpace == nil {
		t.Fatal("missing Work space")
	}

	updates := make(chan func(), 8)
	a.search.async = true
	a.runAsync = func(fn func()) { updates <- fn }
	defer func() {
		a.search.async = false
		a.runAsync = nil
	}()

	// Write a new document in the inactive Work space and open the command bar.
	if err := writeNative(workSpace.Root, "AsyncNote.md", "# AsyncNote\n\nZero blocking."); err != nil {
		t.Fatal(err)
	}
	a.openPalette()
	tt.Frame()
	if !a.palette.open {
		t.Fatal("palette did not open immediately on frame 0")
	}
	// Receive both async callbacks (pageTrees scan + search index refresh).
	for range 2 {
		fn := <-updates
		fn()
	}
	a.palette.query = "AsyncNote"
	a.modelChanged()
	tt.Frame()
	res := a.results()
	if len(res) == 0 || res[0].title != "AsyncNote" {
		t.Fatalf("async pageTrees refresh did not discover AsyncNote: %v", res)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	// History Back/Forward triggers directional 90ms micro-glide and settles cleanly.
	a.open("Journal/Ideas.md")
	tt.Frame()
	a.open("Welcome.md")
	tt.Frame()
	a.goHistory(-1)
	tt.Frame()
	if a.navDir != -1 {
		t.Fatalf("expected back navigation micro-glide dir=-1, got %d", a.navDir)
	}
	tt.Advance(36 * time.Millisecond)
	if a.navDir != -1 {
		t.Fatal("history micro-glide ended prematurely")
	}
	tt.Advance(100 * time.Millisecond)
	tt.Frame()
	if a.navDir != 0 {
		t.Fatalf("history micro-glide did not settle: navDir=%d", a.navDir)
	}
}

func TestAllCommandsUndoRedoKeyword(t *testing.T) {
	a, tt := newTestApp(t)
	a.open("Welcome.md")
	tt.Frame()
	tt.Key(ui.Cmd|ui.Shift, ui.KeyP)
	tt.Frame()
	all := a.results()
	tt.Type("标题编号")
	tt.Key(ui.Cmd, ui.KeyZ)
	if a.palette.query != ">" || len(a.results()) != len(all) || !tt.HasText("输入关键词筛选命令") {
		t.Fatalf("undo did not restore all commands: %q", a.palette.query)
	}
	tt.Key(ui.Cmd|ui.Shift, ui.KeyZ)
	if a.palette.query != ">标题编号" || !tt.HasText("开启标题编号") {
		t.Fatalf("redo did not restore the filter: %q", a.palette.query)
	}
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Key(0, ui.KeyEnter)
	if recent := a.prefs.RecentCommands; len(recent) == 0 || recent[0] != all[0].title {
		t.Fatalf("Enter should run the first unfiltered command, got %v", recent)
	}
}

func TestAllCommandsUndoRedoEntry(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Advance(300 * time.Millisecond)
	if err := tt.Click("所有命令"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Cmd, ui.KeyZ)
	if a.palette.query != "" || !tt.HasText("所有命令") || len(a.results()) > paletteLimit {
		t.Fatal("undo did not restore the regular command bar")
	}
	tt.Key(ui.Cmd|ui.Shift, ui.KeyZ)
	if a.palette.query != ">" || len(a.results()) <= paletteLimit {
		t.Fatal("redo did not restore all commands")
	}
}

func TestAllCommandsDefersSearch(t *testing.T) {
	a, tt := newTestApp(t)
	// A refresh requested during an existing scan queues another pass.
	a.search.busy, a.search.again = true, false
	tt.Key(ui.Cmd|ui.Shift, ui.KeyP)
	tt.Frame()
	tt.Type("标题编号")
	tt.Key(ui.Cmd, ui.KeyZ)
	if a.search.again {
		t.Fatal("command-only filtering requested a document scan")
	}
	tt.Key(0, ui.KeyBackspace)
	if !a.search.again || a.palette.query != "" {
		t.Fatal("removing the prefix should start document search")
	}
	a.search.again = false
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Key(ui.Cmd|ui.Shift, ui.KeyZ)
	tt.Type("Welcome")
	if a.search.again || !tt.HasText("Welcome") {
		t.Fatal("regular search should reuse the first refresh")
	}
}
