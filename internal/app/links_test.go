package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	model "github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/egoist/mygo/ui"
)

func fillerParagraphs(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "Paragraph %d fills the page.\n\n", i)
	}
	return b.String()
}

func writePage(t *testing.T, a *App, rel, markdown string) {
	t.Helper()
	if err := vault.Write(root(a), rel, markdown); err != nil {
		t.Fatal(err)
	}
	a.refreshTree()
}

func headingBlock(t *testing.T, d *document, text string) *model.Block {
	t.Helper()
	for _, b := range d.ed.Doc.Blocks {
		if b.Kind == "heading" && b.Text() == text {
			return b
		}
	}
	t.Fatalf("no heading %q in %s", text, d.rel)
	return nil
}

// pageY is where block id shows, from the top of the page and negative
// above it.
func pageY(t *testing.T, d *document, id string) float32 {
	t.Helper()
	leaf, ok := d.ed.Engine.LeafByID(id)
	if !ok {
		t.Fatalf("no text in block %s of %s", id, d.rel)
	}
	r, _, ok := d.ed.BoundsForRange(ui.TextInputRange{Start: leaf.Start, End: leaf.Start})
	if !ok {
		t.Fatalf("no place for block %s of %s", id, d.rel)
	}
	return r.Y - d.ed.Scroll.Y()
}

func atTopOfPage(t *testing.T, d *document, id string) bool {
	t.Helper()
	// A jump leaves 48 DIP above the heading, whose first line sits a
	// little lower; before it the heading is hundreds of DIPs below.
	y := pageY(t, d, id)
	return y >= 0 && y <= 120
}

func TestFollowLinkJumpsToHeading(t *testing.T) {
	a, tt := newTestApp(t)
	writePage(t, a, "Guide.md", "# Guide\n\n[Jump](#目标)\n\n"+fillerParagraphs(40)+"## 目标\n\nTarget body.\n\n"+fillerParagraphs(40))
	a.open("Guide.md")
	settle(tt)
	target := headingBlock(t, a.doc, "目标")
	if y := pageY(t, a.doc, target.ID); y < 600 {
		t.Fatalf("the heading shows at %.0f from the top; the test needs it off-screen", y)
	}
	surface, ok := tt.Find("文档")
	if !ok {
		t.Fatal("no page")
	}
	jump := func() (float32, float32) {
		t.Helper()
		leaf, _ := a.doc.ed.Engine.LeafByID(a.doc.ed.Doc.Blocks[1].ID)
		r, _, ok := a.doc.ed.BoundsForRange(ui.TextInputRange{Start: leaf.Start + 1, End: leaf.Start + 1})
		if !ok {
			t.Fatal("no bounds for the link")
		}
		return surface.X + r.X + 2, surface.Y + r.Y + r.H/2 - a.doc.ed.Scroll.Y()
	}

	x, y := jump()
	tt.Press(ui.Point{X: x, Y: y}, ui.Cmd)
	tt.Release(ui.Point{X: x, Y: y})
	settle(tt)
	if a.doc.rel != "Guide.md" || !atTopOfPage(t, a.doc, target.ID) {
		t.Fatalf("⌘-clicking the link left %s with the heading at %.0f", a.doc.rel, pageY(t, a.doc, target.ID))
	}

	// The popover closes over where the link leads.
	a.doc.ed.Scroll.SetY(0)
	tt.Frame()
	x, y = jump()
	tt.ClickAt(ui.Point{X: x, Y: y})
	tt.Frame()
	if !tt.HasText("编辑链接") {
		t.Fatalf("clicking the link did not open its popover: %q", tt.Texts())
	}
	if err := tt.Click("打开链接"); err != nil {
		t.Fatal(err)
	}
	settle(tt)
	if tt.HasText("编辑链接") {
		t.Fatalf("the popover stayed open over the heading: %q", tt.Texts())
	}
	if !atTopOfPage(t, a.doc, target.ID) {
		t.Fatalf("opening the link from its popover left the heading at %.0f", pageY(t, a.doc, target.ID))
	}

	// A heading that isn't there says so instead of doing nothing.
	scroll := a.doc.ed.Scroll.Y()
	a.notices = nil
	a.followLink("#不存在")
	if len(a.notices) == 0 || !strings.Contains(a.notices[len(a.notices)-1], "找不到链接目标") {
		t.Fatalf("a link to a missing heading said nothing; notices %v", a.notices)
	}
	settle(tt)
	if a.doc.ed.Scroll.Y() != scroll {
		t.Fatalf("a link to a missing heading scrolled from %.0f to %.0f", scroll, a.doc.ed.Scroll.Y())
	}
}

func TestFollowLinkMatchesHeadings(t *testing.T) {
	a, tt := newTestApp(t)
	writePage(t, a, "Guide.md", "# Guide\n\n"+fillerParagraphs(40)+
		"## Getting Started\n\nIntro.\n\n"+fillerParagraphs(20)+
		"## What's New?\n\nIntro.\n\n"+fillerParagraphs(20)+
		"## 重复\n\nFirst.\n\n"+fillerParagraphs(20)+
		"## 重复\n\nSecond.\n\n"+fillerParagraphs(40))
	a.open("Guide.md")
	settle(tt)
	var repeated []*model.Block
	for _, b := range a.doc.ed.Doc.Blocks {
		if b.Kind == "heading" && b.Text() == "重复" {
			repeated = append(repeated, b)
		}
	}
	for _, c := range []struct{ fragment, heading string }{
		{"#getting-started", "Getting Started"},
		{"#Getting%20Started", "Getting Started"},
		{"#whats-new", "What's New?"},
		{"#WHAT'S NEW?", "What's New?"},
		{"#重复", "重复"},
	} {
		a.doc.ed.Scroll.SetY(0)
		tt.Frame()
		a.followLink(c.fragment)
		settle(tt)
		if !atTopOfPage(t, a.doc, headingBlock(t, a.doc, c.heading).ID) {
			t.Errorf("%s left %q at %.0f", c.fragment, c.heading, pageY(t, a.doc, headingBlock(t, a.doc, c.heading).ID))
		}
	}
	// Of two headings with one name, the link goes to the first.
	if len(repeated) != 2 || pageY(t, a.doc, repeated[1].ID) <= 120 {
		t.Errorf("the link did not go to the first of two headings with one name")
	}
}

func TestFollowLinkToHeadingAtEnd(t *testing.T) {
	a, tt := newTestApp(t)
	writePage(t, a, "Guide.md", "# Guide\n\n"+fillerParagraphs(60)+"## 尾\n\nEnd.\n")
	a.open("Guide.md")
	settle(tt)
	a.followLink("#尾")
	settle(tt)
	// The page cannot scroll past its end, so the heading shows lower.
	if y := pageY(t, a.doc, headingBlock(t, a.doc, "尾").ID); y < 0 || y > 600 {
		t.Fatalf("the last heading shows at %.0f", y)
	}
}

func TestFollowLinkUnfoldsTheHeading(t *testing.T) {
	a, tt := newTestApp(t)
	writePage(t, a, "Guide.md", "# Guide\n\n"+fillerParagraphs(40)+"## 容器\n\nIntro.\n\n### 目标\n\nTarget body.\n\n"+fillerParagraphs(40))
	a.open("Guide.md")
	settle(tt)
	a.doc.ed.Engine.ToggleFold(headingBlock(t, a.doc, "容器").ID)
	tt.Frame()
	if !headingBlock(t, a.doc, "容器").Folded {
		t.Fatal("the heading did not fold")
	}
	target := headingBlock(t, a.doc, "目标")
	a.followLink("#目标")
	settle(tt)
	if headingBlock(t, a.doc, "容器").Folded {
		t.Fatal("the link left folded the heading that hides its target")
	}
	if !atTopOfPage(t, a.doc, target.ID) {
		t.Fatalf("the hidden heading shows at %.0f after following the link", pageY(t, a.doc, target.ID))
	}
}

func TestFollowLinkFromSourceMode(t *testing.T) {
	a, tt := newTestApp(t)
	writePage(t, a, "Guide.md", "# Guide\n\n"+fillerParagraphs(40)+"## 目标\n\nTarget body.\n\n"+fillerParagraphs(40))
	a.open("Guide.md")
	settle(tt)
	a.doc.toggleMode()
	settle(tt)
	if !a.doc.source {
		t.Fatal("the document did not enter source mode")
	}
	a.notices = nil
	a.followLink("#不存在")
	if len(a.notices) == 0 || !strings.Contains(a.notices[len(a.notices)-1], "找不到链接目标") {
		t.Fatalf("a link to a missing heading said nothing; notices %v", a.notices)
	}
	if !a.doc.source {
		t.Fatal("a link to a missing heading left source mode")
	}
	a.followLink("#目标")
	settle(tt)
	if a.doc.source || !atTopOfPage(t, a.doc, headingBlock(t, a.doc, "目标").ID) {
		t.Fatalf("following the link from source mode: source=%v heading at %.0f", a.doc.source, pageY(t, a.doc, headingBlock(t, a.doc, "目标").ID))
	}
}

func TestFollowLinkOfOtherAddresses(t *testing.T) {
	a, tt := newTestApp(t)
	writePage(t, a, "Guide.md", "# Guide\n\n"+fillerParagraphs(40)+"## 目标\n\nTarget body.\n\n"+fillerParagraphs(40))
	a.open("Guide.md")
	settle(tt)
	a.followLink("#目标")
	settle(tt)
	scroll := a.doc.ed.Scroll.Y()

	var opened string
	a.openExternal = func(target string) { opened = target }
	a.notices = nil
	a.followLink("https://example.com/page#section")
	if opened != "https://example.com/page#section" {
		t.Fatalf("the web address opened as %q", opened)
	}
	a.followLink("#")
	if len(a.notices) != 0 || a.doc.ed.Scroll.Y() != scroll {
		t.Fatalf("an empty fragment did something: notices %v, scroll %.0f then %.0f", a.notices, scroll, a.doc.ed.Scroll.Y())
	}
}

func TestFollowLinkJumpsToHeadingOfAnotherDocument(t *testing.T) {
	a, tt := newTestApp(t)
	writePage(t, a, "Guide.md", "# Guide\n\n[Other](Other.md#用法)\n")
	writePage(t, a, "Other.md", "# Other\n\n"+fillerParagraphs(40)+"## 用法\n\nUsage body.\n\n"+fillerParagraphs(40))
	a.open("Guide.md")
	settle(tt)
	a.followLink("Other.md#用法")
	settle(tt)
	if a.doc.rel != "Other.md" {
		t.Fatalf("the link opened %q", a.doc.rel)
	}
	if !atTopOfPage(t, a.doc, headingBlock(t, a.doc, "用法").ID) {
		t.Fatalf("the other document's heading shows at %.0f", pageY(t, a.doc, headingBlock(t, a.doc, "用法").ID))
	}

	// Without the heading the document still opens, and the link says so.
	a.notices = nil
	a.followLink("Guide.md#缺的标题")
	if len(a.notices) == 0 || !strings.Contains(a.notices[len(a.notices)-1], "找不到链接目标") {
		t.Fatalf("a link to a missing heading of another document said nothing; notices %v", a.notices)
	}
	settle(tt)
	if a.doc.rel != "Guide.md" {
		t.Fatalf("the link opened %q", a.doc.rel)
	}
}

// macOS has files whose names spell é as e and an accent. A link typed the
// usual way leads to that file under the name the sidebar has it by, and never
// makes a second document of it.
func TestFollowLinkToDecomposedName(t *testing.T) {
	a, tt := newTestApp(t)
	const composed, onDisk = "caf\u00e9 \u304c", "cafe\u0301 \u304b\u3099.md"
	writePage(t, a, "Links.md", "# Links\n\n[["+composed+"]]\n\n[plain](caf%C3%A9%20%E3%81%8C.md)\n")
	writePage(t, a, onDisk, "# Coffee\n\nfirst\n")
	a.refreshTree()
	a.open("Links.md")
	settle(tt)
	if got := a.wikiSuggest("caf\u00e9"); len(got) == 0 || got[0].Name != vault.Title(onDisk) {
		t.Errorf("typing the name suggests %v", got)
	}
	a.openWiki(composed)
	settle(tt)
	if a.doc.rel != onDisk {
		t.Fatalf("the wiki link opened %q", a.doc.rel)
	}
	root := a.state.ActiveSpace().Root
	if _, err := os.Stat(filepath.Join(root, composed+".md")); err != nil {
		return // this disk tells the two spellings apart, so the plain link leads nowhere
	}
	a.open("Links.md")
	settle(tt)
	a.followLink("caf%C3%A9%20%E3%81%8C.md")
	settle(tt)
	if a.doc.rel != onDisk {
		t.Fatalf("the plain link opened %q", a.doc.rel)
	}
}

// "#" starts a heading in a [[link]], so a document with one in its name is
// linked to the ordinary way, and the link leads there.
func TestCompletingALinkToANameWithAHash(t *testing.T) {
	a, tt := newTestApp(t)
	const name = "C# [v2] 100%"
	writePage(t, a, "Notes/"+name+".md", "# Sharp\n\nbody\n")
	for from, typed := range map[string]string{"Notes/One.md": " [[C", "Notes/Two.md": " @C"} {
		writePage(t, a, from, "# From\n\ntext \n")
		a.open(from)
		settle(tt)
		a.doc.ed.Focus()
		a.doc.ed.SetSelection(a.doc.ed.Len(), a.doc.ed.Len())
		tt.Frame()
		tt.Type(typed)
		tt.Frame()
		tt.Key(0, ui.KeyEnter)
		tt.Type(" after")
		tt.Frame()
		if got, want := editor.ExportMarkdown(a.doc.ed.Doc), `](C%23%20[v2]%20100%25.md) after`; !strings.Contains(got, want) {
			t.Fatalf("%s: the document reads %q, want %q in it", typed, got, want)
		}
		a.followLink(a.doc.ed.Engine.LinkURLs()[0])
		settle(tt)
		if a.doc.rel != "Notes/"+name+".md" {
			t.Fatalf("%s: the link opened %q", typed, a.doc.rel)
		}
	}
}

// With autosave off, the heading is reached once the user has said what to
// do with the document open now.
func TestFollowLinkWaitsForUnsavedPrompt(t *testing.T) {
	a, tt := newTestApp(t)
	writePage(t, a, "Guide.md", "# Guide\n\n[Other](Other.md#用法)\n")
	writePage(t, a, "Other.md", "# Other\n\n"+fillerParagraphs(40)+"## 用法\n\nUsage body.\n\n"+fillerParagraphs(40))
	a.open("Guide.md")
	settle(tt)
	a.prefs.NoAutosave = true
	draft := func() {
		t.Helper()
		a.doc.ed.ReplaceText(nil, "Draft ")
		tt.Frame()
		if !a.doc.dirty() {
			t.Fatal("the document did not stay unsaved")
		}
	}
	prompted := func() {
		t.Helper()
		tt.Frame()
		if !a.unsaved.open || a.doc.rel != "Guide.md" {
			t.Fatalf("no prompt before leaving the unsaved document: open=%v doc=%q", a.unsaved.open, a.doc.rel)
		}
	}

	draft()
	a.followLink("Other.md#用法")
	prompted()
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	settle(tt)
	if a.unsaved.open || a.doc.rel != "Guide.md" {
		t.Fatalf("cancel left the prompt %v on %q", a.unsaved.open, a.doc.rel)
	}

	// A link given up on waits for nothing: opening the document another
	// way starts at its top.
	a.open("Other.md")
	prompted()
	if err := tt.Click("不保存"); err != nil {
		t.Fatal(err)
	}
	settle(tt)
	if a.doc.rel != "Other.md" || a.doc.ed.Scroll.Y() != 0 {
		t.Fatalf("after giving up the link, %q shows at %.0f", a.doc.rel, a.doc.ed.Scroll.Y())
	}

	a.open("Guide.md")
	settle(tt)
	draft()
	a.followLink("Other.md#用法")
	prompted()
	if err := tt.Click("保存"); err != nil {
		t.Fatal(err)
	}
	settle(tt)
	if a.unsaved.open || a.doc.rel != "Other.md" {
		t.Fatalf("saving did not go on to %q", a.doc.rel)
	}
	if !atTopOfPage(t, a.doc, headingBlock(t, a.doc, "用法").ID) {
		t.Fatalf("after saving, the heading shows at %.0f", pageY(t, a.doc, headingBlock(t, a.doc, "用法").ID))
	}
}

func TestFollowLinkJumpsInDocumentWindow(t *testing.T) {
	a, tt := newTestApp(t)
	var made []*fakeWindow
	a.newWindow = func(title string, view func(), close func() bool) windowHandle {
		w := &fakeWindow{title: title, view: view, close: close}
		made = append(made, w)
		return w
	}
	writePage(t, a, "Guide.md", "# Guide\n\n[Other](Other.md#用法)\n")
	writePage(t, a, "Other.md", "# Other\n\n"+fillerParagraphs(40)+"## 用法\n\nUsage body.\n\n"+fillerParagraphs(40))
	a.open("Other.md")
	settle(tt)
	a.openInWindow(a.state.ActiveSpace(), "Other.md")
	a.open("Guide.md")
	window := ui.NewTester(made[0].view, 900, 700)
	settle(window)

	a.followLink("Other.md#用法")
	settle(window)
	other := a.windows[0].doc
	if made[0].focused != 1 || a.doc.rel != "Guide.md" || other.rel != "Other.md" {
		t.Fatalf("the link focused the window %d times on %q, with %q in the main window", made[0].focused, other.rel, a.doc.rel)
	}
	if !atTopOfPage(t, other, headingBlock(t, other, "用法").ID) {
		t.Fatalf("the heading in the window shows at %.0f", pageY(t, other, headingBlock(t, other, "用法").ID))
	}
}

func TestExternalLinkedFileJumpsToHeading(t *testing.T) {
	a, tt := newTestApp(t)
	file := externalFile(t, "Start.md", "[Next](Next.md#标题)")
	next := filepath.Join(filepath.Dir(file), "Next.md")
	if err := os.WriteFile(next, []byte("# Next\n\n"+fillerParagraphs(40)+"## 标题\n\nBody.\n\n"+fillerParagraphs(40)), 0600); err != nil {
		t.Fatal(err)
	}
	if !a.openSystemFile(file) {
		t.Fatal("open")
	}
	a.followLink("Next.md#标题")
	settle(tt)
	if a.doc.fullPath() != next {
		t.Fatalf("the link opened %q", a.doc.fullPath())
	}
	if !atTopOfPage(t, a.doc, headingBlock(t, a.doc, "标题").ID) {
		t.Fatalf("the linked file's heading shows at %.0f", pageY(t, a.doc, headingBlock(t, a.doc, "标题").ID))
	}
}

func TestFollowLinkMissingRelativeDocumentNotifies(t *testing.T) {
	a, tt := newTestApp(t)
	writePage(t, a, "Guide.md", "# Guide\n\nHome\n")
	writePage(t, a, "docs/my notes.md", "# Notes\n\nBody\n")
	writePage(t, a, "docs/sub.md", "# Sub\n\nBody\n")
	a.open("Guide.md")
	settle(tt)

	if err := os.Mkdir(filepath.Join(root(a), "folder.md"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"docs/missing.md", "../outside.md", "folder.md"} {
		a.notices = nil
		a.followLink(bad)
		if len(a.notices) == 0 || !strings.Contains(a.notices[len(a.notices)-1], "找不到链接目标") {
			t.Fatalf("followLink(%q) did not notify: notices=%v", bad, a.notices)
		}
		if a.doc.rel != "Guide.md" {
			t.Fatalf("followLink(%q) changed active doc to %q", bad, a.doc.rel)
		}
	}

	a.followLink("docs/my%20notes.md")
	settle(tt)
	if a.doc.rel != "docs/my notes.md" {
		t.Fatalf("percent-encoded link opened %q", a.doc.rel)
	}

	a.open("Guide.md")
	a.followLink(`docs\sub.md`)
	settle(tt)
	if a.doc.rel != "docs/sub.md" {
		t.Fatalf("backslash link opened %q", a.doc.rel)
	}
}

// "#" starts a heading in a [[link]], so once a document has a name with one,
// the links to it are ordinary ones. They lead there, and to its next name.
func TestLinksFollowARenameToANameWithAHash(t *testing.T) {
	a, tt := newTestApp(t)
	writePage(t, a, "外面.md", "# 外面\n\n## 计划\n\n正文\n")
	const beside = "# 目录\n\n见 _这里_ 的 **[[外面]]**、[[外面|别名]] 和 [[外面#计划]]。\n\n| 名称 | 说明 |\n| --- | --- |\n| [[外面\\|一]] | `[[外面]]` |\n"
	writePage(t, a, "目录.md", beside)
	writePage(t, a, "资料/深处.md", "# 深处\n\n* [[外面]]\n")
	writePage(t, a, "打开.md", "# 打开\n\n先看 [[外面]] 再写\n\n![[外面#计划]]\n")
	a.open("打开.md")
	settle(tt)
	a.doc.ed.SetSelection(a.doc.ed.Len(), a.doc.ed.Len())

	renameTo(a, tt, "外面.md", "外面 #2")
	const url = "外面%20%232.md"
	want := strings.NewReplacer("`[[外面]]`", "`[[外面]]`", "[[外面]]", "[外面 #2]("+url+")", "[[外面|别名]]", "[别名]("+url+")",
		"[[外面#计划]]", "[外面 #2]("+url+"#计划)", `[[外面\|一]]`, "[一]("+url+")").Replace(beside)
	if got := mustRead(t, root(a), "目录.md"); got != want {
		t.Errorf("目录.md is\n%s\nwant\n%s", got, want)
	}
	inFile(t, a, "资料/深处.md", "* [外面 #2](../"+url+")")
	if !a.flush() {
		t.Fatal("not saved")
	}
	inFile(t, a, "打开.md", "先看 [外面 #2]("+url+") 再写", "![[外面#计划]]")
	a.doc.ed.Undo()
	if got := a.doc.plainText(); !strings.Contains(got, "先看 [[外面]] 再写") {
		t.Errorf("undone, the page reads %q", got)
	}
	a.doc.ed.Redo()
	a.followLink(url)
	settle(tt)
	if a.doc.rel != "外面 #2.md" {
		t.Fatalf("the link opens %s", a.doc.rel)
	}

	renameTo(a, tt, "外面 #2.md", "外头")
	inFile(t, a, "目录.md", "[别名](外头.md)", "(外头.md#计划)")
	inFile(t, a, "资料/深处.md", "(../外头.md)")
	inFile(t, a, "打开.md", "(外头.md)")
}

// An ordinary link reaches no other space, and a board has none. There a link
// keeps the name that it has, rather than get one that means another document.
func TestLinksThatCannotNameAHashStay(t *testing.T) {
	a, tt := newTestApp(t)
	other := a.state.Add("Other", t.TempDir())
	writePage(t, a, "外面.md", "# 外面\n")
	if err := vault.Write(other.Root, "别处.md", "# 别处\n\n[[外面]]\n"); err != nil {
		t.Fatal(err)
	}
	a.refreshTree()
	settle(tt)
	renameTo(a, tt, "外面.md", "外面 #2")
	if got := mustRead(t, other.Root, "别处.md"); !strings.Contains(got, "[[外面]]") {
		t.Errorf("别处.md is %q", got)
	}
	renameTo(a, tt, "外面 #2.md", "外面")
	a.openAnywhere(other.ID, "别处.md")
	settle(tt)
	a.openWiki("外面")
	settle(tt)
	if a.doc.space.ID == other.ID || a.doc.rel != "外面.md" {
		t.Errorf("the link opens %s", a.doc.rel)
	}
}
