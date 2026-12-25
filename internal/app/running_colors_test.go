package app

import (
	"fmt"
	"image"
	"image/draw"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/agent"
	"github.com/Ciao1019/ArcMD/internal/dbview"
	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/prefs"
	"github.com/Ciao1019/ArcMD/internal/space"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/Ciao1019/ArcMD/internal/whiteboard"
	"github.com/egoist/mygo/ui"
)

// The themes the spaces of these tests change between.
var (
	followsDesktop = space.Theme{Colors: []string{"#3B82F6"}, Intensity: 0.5}
	greenFollows   = space.Theme{Colors: []string{"#10B981"}, Intensity: 0.5}
	alwaysDark     = space.Theme{Colors: []string{"#E5484D", "#7C3AED"}, Intensity: 0.8, Appearance: space.AppearanceDark}
	alwaysLight    = space.Theme{Colors: []string{"#10B981"}, Intensity: 0.6, Appearance: space.AppearanceLight}
)

// colorsApp has two spaces, the first with the theme given and the other
// always dark, and some of everything the sidebar lists.
func colorsApp(t *testing.T, theme space.Theme) *App {
	t.Helper()
	a, first := newTestApp(t)
	first.Close() // one window shows the app: a second would take its focus
	a.prefs.AI = prefs.AI{Provider: "openai", Model: "test-model"}
	a.qa.secrets = memSecrets{apiKeySecret: []byte("sk-test")}
	home := a.state.ActiveSpace()
	other := a.state.Add("Work", t.TempDir())
	dark := alwaysDark
	home.Theme, other.Theme = &theme, &dark
	seedAppDatabase(t, a, "Tasks")
	for _, sp := range []*space.Space{home, other} {
		for _, f := range [][2]string{
			{"Tasks/a.md", "# Alpha\n"}, {"Plans/one.md", "# One\n\nFirst. #plan\n"}, {"Plans/two.md", "# Two\n\nSecond.\n"},
			{"Shut/x.md", "# X\n"}, {"Pinned.md", "# Pinned\n"}, {"Star.md", "# Star\n"}, {"Page.html", "<h1>Page</h1>"},
		} {
			if err := vault.Write(sp.Root, f[0], f[1]); err != nil {
				t.Fatal(err)
			}
		}
		sp.SetExpanded("Plans", true)
		// The space's page sorts by the time of the last change.
		at := time.Now()
		filepath.WalkDir(sp.Root, func(path string, d os.DirEntry, err error) error {
			at = at.Add(-time.Second)
			return os.Chtimes(path, at, at)
		})
	}
	home.SetExpanded("Tasks.db.md", true)
	a.refreshTree()
	a.togglePin(home, "Pinned.md")
	a.toggleFavorite(home, "Star.md")
	a.sidebarChanged()
	return a
}

// colorsWindow shows view in the desktop's appearance from its first frame,
// as a program started in it does.
func colorsWindow(view func(), w, h float32, dark bool) *ui.Tester {
	tt := ui.NewTesterWith(view, w, h, ui.TesterOptions{Dark: dark})
	tt.SetLocale("zh-Hans")
	tt.SetTitleBar(ui.TitleBar{Height: 46, Left: 78})
	settle(tt)
	return tt
}

func colorsMain(t *testing.T, theme space.Theme, dark bool) (*App, *ui.Tester) {
	t.Helper()
	a := colorsApp(t, theme)
	return a, colorsWindow(a.View, 1360, 860, dark)
}

// samePicture compares what two windows show, and with ARCMD_SNAPSHOT set
// keeps the pictures that differ.
func samePicture(t *testing.T, name string, got, want image.Image) {
	t.Helper()
	b, n, where := got.Bounds(), 0, image.Rectangle{}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r1, g1, b1, _ := got.At(x, y).RGBA()
			r2, g2, b2, _ := want.At(x, y).RGBA()
			if max(r1, r2)-min(r1, r2)+max(g1, g2)-min(g1, g2)+max(b1, b2)-min(b1, b2) > 6*257 {
				n++
				where = where.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	if n == 0 && b == want.Bounds() {
		return
	}
	t.Errorf("%s: %d pixels at %v differ", name, n, where)
	if dir := os.Getenv("ARCMD_SNAPSHOT"); dir != "" {
		file := filepath.Join(dir, "colors-"+strings.NewReplacer("/", "-", " ", "-").Replace(t.Name()+"-"+name))
		writePNG(t, file+"-got.png", got)
		writePNG(t, file+"-want.png", want)
	}
}

// ask opens the assistant on a conversation with every kind of row whose
// colors are taken while it is built.
func ask(a *App, tt *ui.Tester) {
	s := a.qaSession(a.state.ActiveSpace().ID)
	turn := &qaTurn{
		question: "What is planned?",
		steps: []*qaStep{
			{call: agent.ToolCall{ID: "1", Name: agent.ToolRead, Args: `{"path":"Plans/one.md","start_line":1,"end_line":3}`}, done: true, result: "1→# One"},
		},
		expanded: true, userToggled: true,
		answer: "The plan is in [Plans/one.md#L1-L3] and `code`, with $a^2$:\n\n$$\\frac{a}{b}$$\n\n```go\nfunc plan() string { return \"one\" }\n```\n\n| A | B |\n| --- | --- |\n| 1 | 2 |\n",
	}
	s.turns = []*qaTurn{turn}
	// The outline beside the answers is placed by the panel's height, which
	// is known once the panel was shown.
	for _, a.qa.open = range []bool{true, false, true} {
		a.modelChanged()
		settle(tt)
	}
}

// discuss opens the comments panel on two threads.
func discuss(a *App) {
	d := a.doc
	block := d.ed.Doc.Blocks[1]
	for _, text := range []string{"Is this right?", "I think so."} {
		a.startCommentDraft(d, editor.CommentSelection{BlockID: block.ID, Start: 0, End: 5})
		d.commentsDraftText = text
		a.submitCommentDraft(d)
	}
	d.commentsPopoverOpen, d.commentsOpen = false, true
	a.modelChanged()
}

func center(t *testing.T, tt *ui.Tester, name string) ui.Point {
	t.Helper()
	r, ok := tt.Find(name)
	if !ok {
		t.Fatalf("no %q in %q", name, tt.Texts())
	}
	return ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}
}

// hoverFolder shows the preview of the folder Shut.
func hoverFolder(t *testing.T, tt *ui.Tester) {
	t.Helper()
	tt.MoveTo(center(t, tt, "Shut"))
	tt.Frame()
	settle(tt)
	settle(tt)
}

// A colorScene is something the main window shows. One that is a menu of the
// moment keeps the colors it was opened in, and one that shows the look of a
// space yet to be made follows the desktop.
type colorScene struct {
	name       string
	menu, auto bool
	open       func(t *testing.T, a *App, tt *ui.Tester)
	last       func(tt *ui.Tester) // right before the picture
}

var colorScenes = []colorScene{
	{name: "document", open: func(t *testing.T, a *App, tt *ui.Tester) { a.open("Plans/one.md") }},
	{name: "database", open: func(t *testing.T, a *App, tt *ui.Tester) { a.open("Tasks.db.md") }},
	{name: "split", open: func(t *testing.T, a *App, tt *ui.Tester) {
		a.open("Plans/one.md")
		a.openSplit(a.state.ActiveSpace(), "Plans/two.md", false, false)
	}},
	{name: "empty pane", open: func(t *testing.T, a *App, tt *ui.Tester) {
		a.open("Plans/one.md")
		settle(tt)
		a.addSplitPane()
		settle(tt)
		tt.Key(0, ui.KeyEscape) // the list of documents that comes with it
	}},
	{name: "focus mode", open: func(t *testing.T, a *App, tt *ui.Tester) { a.open("Plans/one.md"); settle(tt); a.toggleFocus() }},
	{name: "assistant", open: func(t *testing.T, a *App, tt *ui.Tester) { a.open("Plans/one.md"); settle(tt); ask(a, tt) }},
	{name: "comments", open: func(t *testing.T, a *App, tt *ui.Tester) { a.open("Plans/one.md"); settle(tt); discuss(a) }},
	{name: "home", open: func(t *testing.T, a *App, tt *ui.Tester) { a.openSpaceHome() }},
	{name: "cards", open: func(t *testing.T, a *App, tt *ui.Tester) { a.openLibrary(libCards) }},
	{name: "trash", open: func(t *testing.T, a *App, tt *ui.Tester) { a.openLibrary(libTrash) }},
	{name: "update log", open: func(t *testing.T, a *App, tt *ui.Tester) { a.openWhatsNew(Version) }},
	{name: "settings", open: func(t *testing.T, a *App, tt *ui.Tester) { a.openSettings("appearance") }},
	{name: "new space", auto: true, open: func(t *testing.T, a *App, tt *ui.Tester) { a.newSpaceForm() }},
	{name: "icon picker", open: func(t *testing.T, a *App, tt *ui.Tester) {
		a.editSpaceProperty(a.state.ActiveSpace(), "icon")
	}},
	{name: "folder preview", open: func(t *testing.T, a *App, tt *ui.Tester) { a.open("Plans/one.md"); settle(tt); hoverFolder(t, tt) },
		last: func(tt *ui.Tester) { tt.Type("x"); tt.Frame() }}, // the caret starts to blink anew
	{name: "text field's menu", menu: true, open: func(t *testing.T, a *App, tt *ui.Tester) {
		a.openPalette()
		settle(tt)
		tt.RightClickAt(center(t, tt, "命令栏"))
	}},
}

func (sc colorScene) picture(tt *ui.Tester) image.Image {
	settle(tt)
	settle(tt)
	if sc.last != nil {
		sc.last(tt)
	}
	return tt.Image()
}

// A running window looks as one started in the appearance or the theme it
// was turned to: its views stay mounted, so a color taken while one was
// built would stay as it was.
func TestRunningWindowTakesNewColors(t *testing.T) {
	changes := []struct {
		name          string
		before, after space.Theme
		dark, darkEnd bool // the desktop
	}{
		{"to dark", followsDesktop, followsDesktop, false, true},
		{"to light", followsDesktop, followsDesktop, true, false},
		{"to a dark theme", followsDesktop, alwaysDark, false, false},
		{"to another color", followsDesktop, greenFollows, false, false},
	}
	// These show nearly all there is; the others turn dark only.
	every := []string{"document", "database", "split", "assistant", "comments", "home", "cards"}
	for _, sc := range colorScenes {
		for _, ch := range changes {
			if sc.menu || ch.name != "to dark" && !slices.Contains(every, sc.name) {
				continue
			}
			t.Run(sc.name+" "+ch.name, func(t *testing.T) {
				a, tt := colorsMain(t, ch.before, ch.dark)
				sc.open(t, a, tt)
				settle(tt)
				settle(tt)
				tt.SetDark(ch.darkEnd)
				after := ch.after
				a.state.ActiveSpace().Theme = &after
				a.modelChanged()
				b, started := colorsMain(t, ch.after, ch.darkEnd)
				sc.open(t, b, started)
				samePicture(t, "running", sc.picture(tt), sc.picture(started))
			})
		}
	}
}

// A space with an appearance of its own does not look at the desktop's.
func TestSpaceLooksTheSameOnAnyDesktop(t *testing.T) {
	for _, sc := range colorScenes {
		if sc.auto {
			continue
		}
		t.Run(sc.name, func(t *testing.T) {
			a, tt := colorsMain(t, alwaysDark, false)
			sc.open(t, a, tt)
			light := sc.picture(tt)
			b, other := colorsMain(t, alwaysDark, true)
			sc.open(t, b, other)
			samePicture(t, "started", light, sc.picture(other))
			if !sc.menu && sc.last == nil {
				tt.SetDark(true)
				samePicture(t, "turned", sc.picture(tt), light)
			}
		})
	}
}

// Going from one space to another leaves nothing of the first one's colors.
func TestSpaceSwitchTakesNewColors(t *testing.T) {
	a, tt := colorsMain(t, alwaysLight, false)
	b, started := colorsMain(t, alwaysLight, false)
	for _, i := range []int{1, 0} {
		for x, w := range map[*App]*ui.Tester{a: tt, b: started} {
			x.switchSpace(x.state.Spaces[i].ID)
			x.modelChanged()
			settle(w)
			settle(w)
		}
		started.Close()
		started = colorsWindow(b.View, 1360, 860, false)
		settle(started)
		samePicture(t, b.state.ActiveSpace().Name, tt.Image(), started.Image())
	}
}

// A document in a window of its own shows its own space's colors, whatever
// the main window shows, and turns with the desktop.
func TestDocumentWindowTakesItsSpacesColors(t *testing.T) {
	board, err := encodeWhiteboardFile("Board"+vault.ExtWhiteboard, whiteboard.StarterScene())
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"Board" + vault.ExtWhiteboard: board, "Paper.pdf": string(buildRichSamplePDF(t)), "Book.epub": string(buildSampleEPUB(t)),
		"Bundle.mdz": string(buildTestProjectMDZ(t)),
		"Doc.md":     "# Doc\n\nSome text with `code` and a #tag.\n\n> quote\n\n| A | B |\n| --- | --- |\n| 1 | 2 |\n",
	}
	app := func(t *testing.T, own, main space.Theme, dark bool) (*App, *ui.Tester) {
		a, tt := colorsMain(t, main, dark)
		sp := a.state.Spaces[1]
		sp.Theme = &own
		db, err := vault.Read(a.state.Spaces[0].Root, "Tasks.db.md")
		if err != nil {
			t.Fatal(err)
		}
		files["Tasks.db.md"] = db
		for rel, text := range files {
			if err := vault.Write(sp.Root, rel, text); err != nil {
				t.Fatal(err)
			}
		}
		return a, tt
	}
	type kind struct{ name, rel string }
	kinds := []kind{
		{"text", "Doc.md"}, {"source", "Doc.md"}, {"record", "Tasks/a.md"}, {"whiteboard", "Board" + vault.ExtWhiteboard}, {"PDF", "Paper.pdf"},
		{"EPUB", "Book.epub"}, {"HTML", "Page.html"}, {"MDZ", "Bundle.mdz"}, {"database", "Tasks.db.md"}, {"database record", "Tasks.db.md"},
	}
	open := func(t *testing.T, a *App, k kind, dark bool) *ui.Tester {
		sp := a.state.Spaces[1]
		d := a.documentForWindow(sp, k.rel)
		if d == nil {
			t.Fatal("no document", k.rel)
		}
		w := &docWindow{doc: d}
		a.windows = []*docWindow{w}
		tt := colorsWindow(func() { a.windowView(w) }, 1000, 640, dark)
		switch k.name {
		case "source":
			a.withDocument(d, a.toggleSource)
		case "whiteboard":
			if err := tt.Click("100%"); err != nil { // until then it is not the zoom shown
				t.Fatal(err)
			}
		case "database record":
			a.openRecordPeek(d, d.dbView.Store, sp, d.dbView.Store.Records()[0], dbview.OpenSidePeek)
		}
		// Whatever changes in the app, the window works out its colors again.
		a.optionsRevision++
		a.modelChanged()
		settle(tt)
		settle(tt)
		return tt
	}
	picture := func(k kind, tt *ui.Tester) image.Image {
		img := tt.Image()
		if k.name == "PDF" {
			// The page is the system's drawing, not twice the same to the bit.
			draw.Draw(img, image.Rect(60, 60, 940, 580), image.Black, image.Point{}, draw.Src)
		}
		return img
	}
	for _, k := range kinds {
		t.Run(k.name, func(t *testing.T) {
			a, _ := app(t, alwaysDark, alwaysLight, false)
			b, _ := app(t, alwaysDark, alwaysDark, true)
			samePicture(t, "beside another space", picture(k, open(t, a, k, false)), picture(k, open(t, b, k, true)))

			a, main := app(t, followsDesktop, followsDesktop, false)
			tt := open(t, a, k, false)
			main.SetDark(true)
			tt.SetDark(true)
			settle(main)
			settle(tt)
			settle(tt)
			b, _ = app(t, followsDesktop, followsDesktop, true)
			samePicture(t, "to dark", picture(k, tt), picture(k, open(t, b, k, true)))
		})
	}
}

// The phone's pages take new colors as the main window does.
func TestPhoneTakesNewColors(t *testing.T) {
	pages := []struct {
		name string
		open []string
	}{
		{"home", nil},
		{"document", []string{"从这里开始"}},
		{"recent", []string{"继续写作"}},
		{"spaces", []string{"资料库"}},
		{"cards", []string{"资料库", "卡片"}},
		{"trash", []string{"资料库", "最近删除"}},
	}
	window := func(t *testing.T, dark bool, open []string) *ui.Tester {
		a, first := phoneTest(t, 393, 826)
		first.Close()
		theme := followsDesktop
		a.state.ActiveSpace().Theme = &theme
		tt := ui.NewTesterWith(a.phoneView, 393, 826, ui.TesterOptions{Dark: dark})
		tt.SetLocale("zh-Hans")
		settle(tt)
		for _, name := range open {
			phoneTap(t, tt, name)
		}
		settle(tt)
		return tt
	}
	for _, p := range pages {
		t.Run(p.name, func(t *testing.T) {
			tt := window(t, false, p.open)
			tt.SetDark(true)
			settle(tt)
			settle(tt)
			samePicture(t, "running", tt.Image(), window(t, true, p.open).Image())
		})
	}
}

// What is being typed goes on where it was when the desktop turns dark.
func TestTypingGoesOnInNewColors(t *testing.T) {
	compose := func(act homeMorphAction) func(*testing.T, *App, *ui.Tester) {
		return func(t *testing.T, a *App, tt *ui.Tester) {
			a.openSpaceHome()
			settle(tt)
			a.setMorphView(homeMorphComposer, act)
		}
	}
	draft := func(act homeMorphAction) func(a *App) string {
		return func(a *App) string { return a.session(a.state.ActiveSpace().ID).morphDrafts[act].text }
	}
	comment := func(anchor ui.Rect) func(*testing.T, *App, *ui.Tester) {
		return func(t *testing.T, a *App, tt *ui.Tester) {
			a.open("Plans/one.md")
			settle(tt)
			if anchor.W == 0 {
				discuss(a)
				settle(tt)
			}
			a.startCommentDraft(a.doc, editor.CommentSelection{BlockID: a.doc.ed.Doc.Blocks[1].ID, Start: 0, End: 5, AnchorRect: anchor})
		}
	}
	focus := func(name string) func(*testing.T, *App, *ui.Tester) {
		return func(t *testing.T, a *App, tt *ui.Tester) {
			settle(tt)
			if err := tt.Focus(name); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, tc := range []struct {
		name string
		open func(t *testing.T, a *App, tt *ui.Tester)
		text func(a *App) string
	}{
		{"note on the space's page", compose(homeActNote), draft(homeActNote)},
		{"title on the space's page", compose(homeActDoc), draft(homeActDoc)},
		{"comment over the text", comment(ui.Rect{X: 500, Y: 300, W: 60, H: 20}), func(a *App) string { return a.doc.commentsDraftText }},
		{"comment in the panel", comment(ui.Rect{}), func(a *App) string { return a.doc.commentsDraftText }},
		{"question", func(t *testing.T, a *App, tt *ui.Tester) {
			a.open("Plans/one.md")
			settle(tt)
			ask(a, tt)
			a.qa.focusInput = true
			a.modelChanged()
		}, func(a *App) string { return a.qa.input }},
		{"settings", func(t *testing.T, a *App, tt *ui.Tester) {
			a.prefs.AI.BaseURL = ""
			a.openSettings(tabAI)
			focus("服务地址")(t, a, tt)
		}, func(a *App) string { return a.prefs.AI.BaseURL }},
		{"new space", func(t *testing.T, a *App, tt *ui.Tester) { a.newSpaceForm() }, func(a *App) string { return a.spaceForm.name }},
		{"document", func(t *testing.T, a *App, tt *ui.Tester) {
			a.open("Plans/one.md")
			focus("文档")(t, a, tt)
		}, func(a *App) string { return a.doc.ed.Doc.Blocks[0].Text() }},
		{"source", func(t *testing.T, a *App, tt *ui.Tester) {
			a.open("Plans/one.md")
			settle(tt)
			a.toggleSource()
		}, func(a *App) string { return a.doc.sourceEffectiveText() }},
		{"folder preview", func(t *testing.T, a *App, tt *ui.Tester) { hoverFolder(t, tt) }, func(a *App) string { return a.preview.query }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, tt := colorsMain(t, followsDesktop, false)
			tc.open(t, a, tt)
			tt.Advance(400 * time.Millisecond)
			settle(tt)
			tt.Type("abc")
			tt.Key(0, ui.KeyLeft)
			settle(tt)
			tt.SetDark(true)
			settle(tt)
			settle(tt)
			tt.Type("def")
			settle(tt)
			if got := tc.text(a); !strings.Contains(got, "abdefc") {
				t.Errorf("typed abc, went back one, turned dark, typed def: %q", got)
			}
		})
	}
}

// A source stays where the reader was when the desktop turns dark, and its
// syntax colored there. The caret at its start is a place like any other.
func TestSourceStaysInNewColors(t *testing.T) {
	scrolled := func(dark bool) (*App, *ui.Tester) {
		a, tt := colorsMain(t, followsDesktop, dark)
		if err := vault.Write(a.state.ActiveSpace().Root, "Long.md", "# Long\n"+strings.Repeat("\nA line of **text** with `code`.\n", 200)); err != nil {
			t.Fatal(err)
		}
		a.refreshTree()
		a.open("Long.md")
		settle(tt)
		a.toggleSource()
		settle(tt)
		field, ok := tt.Find("Markdown 源码编辑器")
		if !ok {
			t.Fatal("no source")
		}
		tt.ClickAt(ui.Point{X: field.X + 2, Y: field.Y + sourcePadTop + 4})
		tt.Scroll(ui.Point{X: 700, Y: 400}, 0, 3000)
		settle(tt)
		return a, tt
	}
	a, tt := scrolled(false)
	before := a.doc.previewScroll.Y()
	if before < 2000 || a.doc.sourceCaret != 0 {
		t.Fatalf("scrolled to %v, the caret at %d", before, a.doc.sourceCaret)
	}
	tt.SetDark(true)
	settle(tt)
	settle(tt)
	if y := a.doc.previewScroll.Y(); y != before {
		t.Errorf("the source moved from %v to %v", before, y)
	}
	_, dark := scrolled(true)
	settle(dark)
	samePicture(t, "source", tt.Image(), dark.Image())
	tt.Type("x")
	settle(tt)
	if text := a.doc.sourceEffectiveText(); !strings.HasPrefix(text, "x# Long") {
		t.Errorf("what is typed is not at the start: %.20q … %q", text, text[len(text)-20:])
	}
}

// The documents of a folder's preview stay where the wheel left them when the
// desktop turns dark, and follow the arrow keys and a search after that.
func TestFolderPreviewStaysInNewColors(t *testing.T) {
	a, tt := colorsMain(t, followsDesktop, false)
	sp := a.state.ActiveSpace()
	for i := range 15 {
		if err := vault.Write(sp.Root, fmt.Sprintf("Shut/note%02d.md", i), "# Note\n"); err != nil {
			t.Fatal(err)
		}
	}
	a.refreshTree()
	settle(tt)
	hoverFolder(t, tt)
	at := func(i int) ui.Rect {
		t.Helper()
		row, ok := tt.AccessByRole(ui.RoleButton, a.preview.items[i].title)
		if !ok {
			t.Fatalf("no row %q in %q", a.preview.items[i].title, tt.Texts())
		}
		return row.Bounds
	}
	top := at(0)
	tt.Scroll(ui.Point{X: top.X + 100, Y: top.Y + 60}, 0, 120)
	settle(tt)
	before := at(0)
	if before.Y != top.Y-120 {
		t.Fatalf("the wheel took the list from %v to %v", top, before)
	}
	tt.SetDark(true)
	settle(tt)
	settle(tt)
	if after := at(0); after != before {
		t.Errorf("the list moved from %v to %v", before, after)
	}
	for range 12 {
		tt.Key(0, ui.KeyDown)
	}
	settle(tt)
	if picked := at(12); a.preview.selected != 12 || picked.Y < top.Y || picked.Y+picked.H > top.Y+6*previewRowPitch+previewListInset {
		t.Errorf("row %d is picked, row 12 is at %v, the first was at %v", a.preview.selected, picked, top)
	}
	tt.Type("note")
	settle(tt)
	if first := at(0); a.preview.selected != 0 || first.Y != top.Y {
		t.Errorf("row %d is picked in a search, the first is at %v, was at %v", a.preview.selected, first, top)
	}
}

// The settings stay open where the reader was when the desktop turns dark.
func TestSettingsStayInNewColors(t *testing.T) {
	a, tt := colorsMain(t, followsDesktop, false)
	a.openSettings("appearance")
	settle(tt)
	tt.Scroll(ui.Point{X: 760, Y: 500}, 0, 300)
	settle(tt)
	before, ok := tt.Find("正文字号")
	if !ok {
		t.Fatalf("no font size in %q", tt.Texts())
	}
	tt.SetDark(true)
	settle(tt)
	settle(tt)
	if after, _ := tt.Find("正文字号"); after != before {
		t.Errorf("the page moved from %v to %v", before, after)
	}
	tt.Key(0, ui.KeyEscape)
	settle(tt)
	if a.settingsOpen {
		t.Fatal("Esc does not close the settings")
	}
}
