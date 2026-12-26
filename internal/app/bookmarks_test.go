package app

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	model "github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/history"
	"github.com/Ciao1019/ArcMD/internal/space"
	"github.com/Ciao1019/ArcMD/internal/uitest"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/egoist/mygo/ui"
)

// bookmarkDoc writes a native document of a title and paragraphs, opens
// it and returns its top-level block IDs.
func bookmarkDoc(t *testing.T, a *App, tt *ui.Tester, rel, markdown string) []string {
	t.Helper()
	data, err := editor.ImportMarkdown(markdown).Encode()
	if err != nil {
		t.Fatal(err)
	}
	if err := vault.Write(root(a), rel, data); err != nil {
		t.Fatal(err)
	}
	a.refreshTree()
	a.open(rel)
	tt.Frame()
	var ids []string
	for _, b := range a.doc.ed.Doc.Blocks {
		ids = append(ids, b.ID)
	}
	return ids
}

// caretOn puts the caret at the start of the top-level block.
func caretOn(a *App, id string) {
	a.doc.ed.Engine.FocusBlock(id)
}

func TestBookmarkToggleAndMark(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Frame()
	ids := bookmarkDoc(t, a, tt, "Long.arcmd", "# Long\n\nFirst part\n\nSecond part\n\nThird part")
	focusDocument(a, tt)
	caretOn(a, ids[2])
	tt.Key(ui.Cmd, ui.KeyD)
	tt.Frame()
	if a.state.BookmarkIndex(a.doc.space.ID, "Long.arcmd", ids[2]) < 0 {
		t.Fatalf("⌘D left no bookmark: %+v", a.state.Bookmarks)
	}
	if a.doc.dirty() {
		t.Fatal("a bookmark must not edit the document")
	}
	saved, err := space.NewStore(a.store.Path()).Load()
	if err != nil || len(saved.Bookmarks) != 1 || saved.Bookmarks[0].Excerpt != "Second part" {
		t.Fatalf("spaces.json bookmarks = %+v, %v", saved, err)
	}
	// The first bookmark of a page without headings slides the outline in.
	tt.Advance(300 * time.Millisecond)
	if !tt.HasText("书签 · 1") {
		t.Fatal("the outline lists no bookmarks")
	}
	// The mark beside the block takes the bookmark away.
	if err := tt.Click("移除书签"); err != nil {
		t.Fatal(err)
	}
	if len(a.state.Bookmarks) != 0 {
		t.Fatalf("the mark left the bookmark: %+v", a.state.Bookmarks)
	}
	// ⌘D twice is no bookmark.
	caretOn(a, ids[1])
	tt.Key(ui.Cmd, ui.KeyD)
	tt.Key(ui.Cmd, ui.KeyD)
	if len(a.state.Bookmarks) != 0 {
		t.Fatalf("⌘D twice = %+v", a.state.Bookmarks)
	}
}

func TestBookmarkStepping(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Frame()
	ids := bookmarkDoc(t, a, tt, "Steps.arcmd", "# Steps\n\nOne\n\nTwo\n\nThree\n\nFour")
	focusDocument(a, tt)
	for _, i := range []int{1, 3} {
		caretOn(a, ids[i])
		tt.Key(ui.Cmd, ui.KeyD)
	}
	caretOn(a, ids[2])
	step := func(key ui.Key, want int) {
		t.Helper()
		tt.Key(ctrlCmd(), key)
		tt.Frame()
		if got := a.doc.ed.CaretBlock(); got != want {
			t.Fatalf("caret in block %d, want %d", got, want)
		}
	}
	step(ui.KeyDown, 3)
	step(ui.KeyDown, 1) // round from the end
	step(ui.KeyUp, 3)   // round from the start
	step(ui.KeyUp, 1)
	// The jump scrolls and lights the block up, then the light fades.
	if a.doc.ed.Engine.LeafAt(a.doc.ed.Caret).Owner != ids[1] {
		t.Fatal("caret not on the bookmarked block")
	}
	tt.Advance(2 * time.Second)
}

func TestBookmarkListOpensOtherDocument(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Frame()
	ids := bookmarkDoc(t, a, tt, "Far.arcmd", "# Far\n\nIntro\n\nThe place to come back to")
	focusDocument(a, tt)
	caretOn(a, ids[2])
	tt.Key(ui.Cmd, ui.KeyD)
	bookmarkDoc(t, a, tt, "Near.arcmd", "# Near\n\nElsewhere")
	tt.Key(ui.Cmd|ui.Shift, ui.KeyD)
	tt.Frame()
	if !a.palette.open || !a.palette.bookmarks || !tt.HasText("The place to come back to") {
		t.Fatal("the bookmark list does not show the bookmark")
	}
	tt.Type("come back")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if a.doc.rel != "Far.arcmd" || a.doc.ed.Engine.LeafAt(a.doc.ed.Caret).Owner != ids[2] {
		t.Fatalf("opened %s at %d", a.doc.rel, a.doc.ed.CaretBlock())
	}
	// Back goes to where the jump left.
	a.goHistory(-1)
	if a.doc.rel != "Near.arcmd" {
		t.Fatalf("back went to %s", a.doc.rel)
	}
}

func TestBookmarkLostAndUndo(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Frame()
	ids := bookmarkDoc(t, a, tt, "Lost.arcmd", "# Lost\n\nKeep\n\nGoes away")
	focusDocument(a, tt)
	caretOn(a, ids[2])
	tt.Key(ui.Cmd, ui.KeyD)
	a.doc.ed.Engine.DeleteBlock(ids[2])
	tt.Frame()
	if len(a.marksOf(a.doc)) != 0 || len(a.state.Bookmarks) != 1 {
		t.Fatal("a deleted block's bookmark must wait, not resolve or go")
	}
	a.openBookmarks()
	tt.Frame()
	if !tt.HasText("位置已失效") {
		t.Fatal("the lost bookmark is not marked")
	}
	a.palette.open = false
	a.doc.ed.Undo()
	tt.Frame()
	if _, ok := a.marksOf(a.doc)[ids[2]]; !ok {
		t.Fatal("undo did not bring the bookmark back")
	}
	// A copy of the block, with the same text, is not the bookmarked one.
	a.doc.ed.Engine.Duplicate(ids[2])
	a.doc.ed.Engine.DeleteBlock(ids[2])
	tt.Frame()
	if len(a.marksOf(a.doc)) != 0 {
		t.Fatal("the bookmark moved to a copy of its block")
	}
}

func TestBookmarkMarkdownFindsBlockByExcerpt(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Frame()
	if err := vault.Write(root(a), "Plain.md", "# Plain\n\nAlpha\n\nBeta"); err != nil {
		t.Fatal(err)
	}
	a.refreshTree()
	a.open("Plain.md")
	tt.Frame()
	focusDocument(a, tt)
	caretOn(a, a.doc.ed.Doc.Blocks[2].ID)
	tt.Key(ui.Cmd, ui.KeyD)
	if a.doc.dirty() {
		t.Fatal("a bookmark converted the Markdown file")
	}
	if _, err := os.Stat(filepath.Join(root(a), "Plain.arcmd")); err == nil {
		t.Fatal("a bookmark wrote a native copy")
	}
	// Read again, the file's blocks have new IDs; the excerpt finds Beta.
	old := a.state.Bookmarks[0].Block
	a.open("Welcome.md")
	tt.Frame()
	if a.residentDoc(a.doc.space.ID, "Plain.md") != nil {
		t.Fatal("the Markdown document stayed in memory")
	}
	a.open("Plain.md")
	tt.Frame()
	beta := a.doc.ed.Doc.Blocks[2]
	if beta.ID == old {
		t.Fatal("the Markdown file kept its block IDs; the test proves nothing")
	}
	if _, ok := a.marksOf(a.doc)[beta.ID]; !ok {
		t.Fatalf("the bookmark did not find Beta again: %+v", a.state.Bookmarks)
	}
}

// Bookmarks stay at their places when a document gets another text as a whole:
// from the source mode, from an earlier version or from a program. The text of
// the place itself may be another one by then.
func TestBookmarksStayWhenTheTextIsReplaced(t *testing.T) {
	const was = "# Page\n\nFirst\n\nSecond\n\nThird\n\n> Quoted one\n>\n> Quoted two\n\nSame\n\nSame\n\nLast\n"
	marked := []string{"Second", "Quoted two", "Last"}
	for _, change := range []struct {
		name string
		text *strings.Replacer
		want []string // where the bookmarks are then, "" for a lost one
	}{
		{"elsewhere", strings.NewReplacer("First", "First of all\n\nMore", "\n\nThird", ""), marked},
		{"the places", strings.NewReplacer("Second", "Second one", "Quoted two", "Quoted, too", "Last", "The end"), []string{"Second one", "Quoted, too", "The end"}},
		{"both", strings.NewReplacer("First", "New\n\nFirst", "Second", "Second one", "Same\n\nSame", "Same"), []string{"Second one", "Quoted two", "Last"}},
		{"moved", strings.NewReplacer("Second\n\nThird", "Third\n\nSecond"), marked},
		{"removed", strings.NewReplacer("Second\n\n", ""), []string{"", "Quoted two", "Last"}},
		{"unclear", strings.NewReplacer("Second", "Another\n\nSecond one"), []string{"", "Quoted two", "Last"}},
	} {
		for _, way := range []string{"source", "version", "program"} {
			t.Run(change.name+" "+way, func(t *testing.T) {
				a, tt := newTestApp(t)
				sp := a.state.ActiveSpace()
				if err := vault.Write(sp.Root, "Page.md", was); err != nil {
					t.Fatal(err)
				}
				next := change.text.Replace(was)
				if way == "version" {
					if err := history.Record(a.historyRoot(sp), "Page.md", next, time.Now().Add(-time.Hour), true); err != nil {
						t.Fatal(err)
					}
				}
				a.refreshTree()
				a.open("Page.md")
				tt.Frame()
				d := a.doc
				for b := range editor.BookmarkBlocks(d.ed.Doc.Blocks) {
					if slices.Contains(marked, b.Text()) {
						a.toggleBookmark(d, b.ID)
					}
				}
				check := func(when string, want []string) {
					t.Helper()
					tt.Frame()
					marks := a.marksOf(d)
					var got []string
					for b := range editor.BookmarkBlocks(d.ed.Doc.Blocks) {
						if _, ok := marks[b.ID]; ok {
							got = append(got, b.Text())
						}
					}
					want = slices.DeleteFunc(slices.Clone(want), func(s string) bool { return s == "" })
					if !slices.Equal(got, want) {
						t.Errorf("%s: the bookmarks are at %q, not at %q", when, got, want)
					}
				}
				check("before", marked)

				switch way {
				case "source":
					a.toggleSource()
					tt.Frame()
					d.preview = change.text.Replace(d.preview)
					a.toggleSource()
				case "version":
					a.openVersions()
					at := slices.IndexFunc(a.versions.versions, func(v history.Version) bool {
						text, err := history.Read(a.historyRoot(sp), "Page.md", v)
						return err == nil && text == next
					})
					a.selectVersion(at)
					a.restoreVersion()
				case "program":
					if err := a.commitMarkdownForControl(sp, "Page.md", next); err != nil {
						t.Fatal(err)
					}
				}
				if got := d.text(); got != next {
					t.Fatalf("the text is %q, not %q", got, next)
				}
				check("replaced", change.want)
				if err := d.ed.Doc.Validate(); err != nil {
					t.Error(err)
				}
				d.ed.Engine.Undo()
				check("undone", marked)
			})
		}
	}
}

// No two blocks get the same ID, and a text that did not change keeps them all.
func TestKeepIDs(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 9))
	words := []string{"One", "Two", "Three", "## Head", "- Item", "> Quote", "---"}
	page := func(parts []string) []*model.Block { return editor.ImportMarkdown(strings.Join(parts, "\n\n")).Blocks }
	ids := func(blocks []*model.Block) (out []string) {
		for b := range editor.BookmarkBlocks(blocks) {
			out = append(out, b.ID)
		}
		return out
	}
	for range 500 {
		var parts []string
		for range r.IntN(12) {
			parts = append(parts, words[r.IntN(len(words))])
		}
		was := page(parts)
		same := page(parts)
		keepIDs(same, was)
		if !slices.Equal(ids(same), ids(was)) {
			t.Fatalf("%q does not keep the IDs", parts)
		}
		for range r.IntN(5) {
			switch at := r.IntN(len(parts) + 1); {
			case at == len(parts) || r.IntN(3) == 0:
				parts = slices.Insert(parts, at, words[r.IntN(len(words))])
			case r.IntN(2) == 0:
				parts = slices.Delete(parts, at, at+1)
			default:
				parts[at] += " more"
			}
		}
		next := page(parts)
		keepIDs(next, was)
		got := ids(next)
		slices.Sort(got)
		if n := len(got); len(slices.Compact(got)) != n {
			t.Fatalf("%q has an ID twice", parts)
		}
	}
}

// Blocks move, change, go and come in any number. Every ID is there once, or
// the document could not be saved, and what did not change has the ID that it
// had, also where it is a cell, or in a column or a quote.
func TestKeepIDsOfBlocksThatMove(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 11))
	long := strings.Repeat("The start of these paragraphs is the same. ", 3)
	kinds := []string{
		"%s", "%s", long + "%s", "## %s", "- %s", "1. %s", "- %s\n  - in %[1]s", "```\n%s\n```",
		"| %s | b %[1]s |\n| --- | --- |\n| c %[1]s | d %[1]s |\n| e %[1]s | f %[1]s |",
		"> %s\n>\n> - q %[1]s\n> - r %[1]s",
		"<div class=\"arcmd-columns\" data-widths=\"50,50\">\n\n<div class=\"arcmd-column\">\n\n%s\n\n- g %[1]s\n\n</div>\n\n<div class=\"arcmd-column\">\n\nh %[1]s\n\n</div>\n\n</div>",
	}
	made := 0
	part := func() string {
		made++
		if r.IntN(8) == 0 {
			return "---"
		}
		return fmt.Sprintf(kinds[r.IntN(len(kinds))], fmt.Sprint("No", made))
	}
	page := func(parts []string) *model.Document {
		return editor.ImportMarkdown("# Page\n\n" + strings.Join(parts, "\n\n") + "\n")
	}
	// ids has those of every block with a text, by its kind and that.
	ids := func(doc *model.Document) map[string]string {
		out := map[string]string{}
		var walk func([]*model.Block)
		walk = func(blocks []*model.Block) {
			for _, b := range blocks {
				if text := b.Text(); text != "" {
					if out[b.Kind+" "+text] != "" {
						t.Fatalf("%q is there twice", text)
					}
					out[b.Kind+" "+text] = b.ID
				}
				walk(b.Children)
			}
		}
		walk(doc.Blocks)
		return out
	}
	for range 3000 {
		parts := []string{part()}
		for range 2 + r.IntN(10) {
			parts = append(parts, part())
		}
		was := page(parts)
		stay := slices.Clone(parts)
		for range 1 + r.IntN(6) {
			switch at := r.IntN(len(parts)); r.IntN(4) {
			case 0: // move
				p := parts[at]
				parts = slices.Delete(parts, at, at+1)
				parts = slices.Insert(parts, r.IntN(len(parts)+1), p)
			case 1:
				parts[at] = part()
			case 2:
				if len(parts) > 1 {
					parts = slices.Delete(parts, at, at+1)
				}
			case 3:
				parts = slices.Insert(parts, at, part())
			}
		}
		next := page(parts)
		keepIDs(next.Blocks, was.Blocks)
		if err := next.Validate(); err != nil {
			t.Fatalf("%q\nafter %q: %v", parts, stay, err)
		}
		stay = slices.DeleteFunc(stay, func(p string) bool { return p == "---" || !slices.Contains(parts, p) })
		if len(stay) == 0 {
			continue
		}
		had, has := ids(was), ids(next)
		for key := range ids(page(stay)) {
			if had[key] == "" || has[key] != had[key] {
				t.Fatalf("%q\nafter %q: %q has another ID", parts, stay, key)
			}
		}
	}
}

// Where two blocks had the same ID, what the user wrote next was not saved.
func TestSavedAfterParagraphsMove(t *testing.T) {
	const (
		was  = "P0\n\nP1\n\nP2\n\nP3\n\nP4\n"
		next = "P0\n\nN1\n\nN2\n\nP3\n\nP1\n\nN3\n\nN4\n\nP4\n"
	)
	for _, way := range []string{"source", "version", "program", "merge"} {
		t.Run(way, func(t *testing.T) {
			a, tt := newTestApp(t)
			sp := a.state.ActiveSpace()
			writePage(t, a, "Move.md", was)
			if way == "version" {
				if err := history.Record(a.historyRoot(sp), "Move.md", next, time.Now().Add(-time.Hour), true); err != nil {
					t.Fatal(err)
				}
			}
			a.open("Move.md")
			tt.Frame()
			switch way {
			case "source":
				a.toggleSource()
				tt.Frame()
				a.doc.preview = next
				a.toggleSource()
			case "version":
				a.openVersions()
				a.selectVersion(0)
				a.restoreVersion()
			case "program":
				if err := a.commitMarkdownForControl(sp, "Move.md", next); err != nil {
					t.Error(err)
				}
			case "merge":
				if err := a.doc.saveMerged(next); err != nil {
					t.Error(err)
				}
			}
			saveSettle(tt)
			a.doc.ed.SetSelection(0, 0)
			a.doc.ed.ReplaceText(nil, "New ")
			saveSettle(tt)
			if text, _ := vault.Read(sp.Root, "Move.md"); text != "New "+next || a.doc.saveErr != nil {
				t.Errorf("the file has %q, %v", text, a.doc.saveErr)
			}
		})
	}
}

func TestBookmarkRestoresLegacyEmbedExcerpts(t *testing.T) {
	a, tt := newTestApp(t)
	const name = "Embeds.md"
	writePage(t, a, name, "# Notes\n\n![[卡片/Alpha]]\n\n![[Guide#Usage]]\n\n![](assets/map.excalidraw.svg)")
	excerpts := []string{"图片 · Alpha", "图片 · Guide", "图片 · map.excalidraw.svg"}
	// Markdown imports regenerate IDs, so the previous excerpt is the only link.
	for i, excerpt := range excerpts {
		a.state.AddBookmark(space.Bookmark{Space: a.doc.space.ID, Path: name,
			Block: "old-" + excerpt, Excerpt: excerpt, Label: excerpt, Created: time.Unix(int64(i+1), 0)})
	}
	a.open(name)
	tt.Frame()
	marks := a.marksOf(a.doc)
	for i, want := range excerpts {
		block := a.doc.ed.Doc.Blocks[i+1]
		if got := marks[block.ID]; got != want {
			t.Fatalf("legacy bookmark %q did not reattach to %q: %v", want, block.URL, marks)
		}
		index := a.state.BookmarkIndex(a.doc.space.ID, name, block.ID)
		if index < 0 || a.state.Bookmarks[index].Excerpt != editor.BlockExcerpt(block) {
			t.Fatal("bookmark did not migrate to the current excerpt")
		}
	}
}

func TestBookmarkRenameInOutline(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Frame()
	ids := bookmarkDoc(t, a, tt, "Named.arcmd", "# Named\n\n## Part\n\nThe figure below")
	focusDocument(a, tt)
	caretOn(a, ids[2])
	tt.Key(ui.Cmd, ui.KeyD)
	tt.Frame()
	if err := tt.RightClick("跳到书签 The figure below"); err != nil {
		t.Fatal(err)
	}
	if err := uitest.ChooseMenuItem(tt, "重命名…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Type("Figure 1")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	b := a.state.Bookmarks[0]
	if b.Label != "Figure 1" || b.Title() != "Figure 1" || !tt.HasText("Figure 1") {
		t.Fatalf("bookmark after the rename = %+v", b)
	}
	// Clicking the entry goes to the block.
	caretOn(a, ids[1])
	if err := tt.Click("跳到书签 Figure 1"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.doc.ed.CaretBlock() != 2 {
		t.Fatalf("the outline entry went to block %d", a.doc.ed.CaretBlock())
	}
}

const bookmarkIntegral = `\int_0^\infty x^2 e^{-x} dx = 2`

func TestFormulaBookmarkInOutline(t *testing.T) {
	for _, mode := range []string{"light", "dark", "narrow"} {
		t.Run(mode, func(t *testing.T) {
			a, tt := newTestApp(t)
			if mode == "dark" {
				tt.SetDark(true)
			}
			tt.Frame()
			ids := bookmarkDoc(t, a, tt, "Math.arcmd", "# Math\n\nBefore\n\n$$\n"+bookmarkIntegral+"\n$$\n\nAfter")
			focusDocument(a, tt)
			caretOn(a, ids[2])
			tt.Key(ui.Cmd, ui.KeyD)
			caretOn(a, ids[0])
			tt.Frame()
			tt.Advance(300 * time.Millisecond)
			if mode == "narrow" {
				tt.Resize(540, 760)
				settle(tt)
				if err := tt.Click("展开目录"); err != nil {
					t.Fatal(err)
				}
				tt.Advance(300 * time.Millisecond)
			}
			assertFormula := func() {
				t.Helper()
				tt.Frame()
				// Keyboard focus can show the bookmark's TeX source in a tooltip
				// after a rename. Dismiss it to check the entry itself.
				if _, shown := tt.AccessByRole(ui.RoleTooltip, ""); shown {
					tt.Key(0, ui.KeyEscape)
				}
				if _, raw := tt.Find(bookmarkIntegral); raw {
					t.Fatal("formula bookmark shows raw TeX instead of the rendered formula")
				}
				row, ok := tt.Find("跳到书签 " + bookmarkIntegral)
				if !ok || row.H <= 28 {
					t.Fatalf("formula bookmark has no room for integral limits: %+v", row)
				}
			}
			assertFormula()
			if a.doc.dirty() || a.state.Bookmarks[0].Excerpt != bookmarkIntegral {
				t.Fatal("rendering a bookmark changed the document or its recovery excerpt")
			}
			if err := tt.Click("跳到书签 " + bookmarkIntegral); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if a.doc.ed.CaretBlock() != 2 {
				t.Fatal("formula bookmark did not reveal its block")
			}
			for _, label := range []string{"Integral", ""} {
				title := a.state.Bookmarks[0].Title()
				if err := tt.RightClick("跳到书签 " + title); err != nil {
					t.Fatal(err)
				}
				if err := uitest.ChooseMenuItem(tt, "重命名…"); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				tt.Key(ui.Cmd, ui.KeyA)
				tt.Key(0, ui.KeyBackspace)
				tt.Type(label)
				tt.Key(0, ui.KeyEnter)
				tt.Frame()
				if a.state.Bookmarks[0].Label != label {
					t.Fatal("formula bookmark did not keep its custom name")
				}
				if label != "" && !tt.HasText(label) {
					t.Fatal("a custom name should replace the formula preview")
				}
			}
			assertFormula()
		})
	}
}

func TestFormulaBookmarkUpdatesAndFallbacks(t *testing.T) {
	for _, source := range []string{bookmarkIntegral, strings.Repeat("x+", 60) + `\frac{a}{b}`, `\frac{a}`, ""} {
		t.Run(source, func(t *testing.T) {
			a, tt := newTestApp(t)
			tt.Frame()
			ids := bookmarkDoc(t, a, tt, "Math.arcmd", "# Math\n\n$$\n"+source+"\n$$")
			focusDocument(a, tt)
			caretOn(a, ids[1])
			tt.Key(ui.Cmd, ui.KeyD)
			tt.Frame()
			tt.Advance(300 * time.Millisecond)
			excerpt := editor.BlockExcerpt(a.doc.ed.Doc.Blocks[1])
			_, raw := tt.Find(excerpt)
			if wantRaw := source == "" || source == `\frac{a}`; raw != wantRaw {
				t.Fatalf("raw excerpt visible = %v, want %v", raw, wantRaw)
			}
			if source != `\frac{a}` {
				return
			}
			// Correcting the source updates the preview without toggling the
			// bookmark; undo returns to the editable text fallback.
			a.doc.ed.SetSelection(a.doc.ed.Len(), a.doc.ed.Len())
			tt.Frame()
			tt.Type("{b}")
			tt.Frame()
			if _, raw := tt.Find(`\frac{a}{b}`); raw || !tt.HasText(`跳到书签 \frac{a}{b}`) {
				t.Fatal("correcting TeX did not update the bookmark preview")
			}
			tt.Key(ui.Cmd, ui.KeyZ)
			tt.Frame()
			if _, raw := tt.Find(source); !raw {
				t.Fatal("undo did not restore the bookmark fallback")
			}
		})
	}
}

func TestBookmarksFollowRename(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Frame()
	ids := bookmarkDoc(t, a, tt, "Before.arcmd", "# Before\n\nText")
	focusDocument(a, tt)
	caretOn(a, ids[1])
	tt.Key(ui.Cmd, ui.KeyD)
	a.renameIn(a.doc.space, "Before.arcmd")
	a.newName = "After"
	a.commitRename()
	tt.Frame()
	if a.state.BookmarkIndex(a.doc.space.ID, "After.arcmd", ids[1]) < 0 {
		t.Fatalf("bookmarks after the rename = %+v", a.state.Bookmarks)
	}
}

func TestBookmarkHoverToAdd(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Frame()
	ids := bookmarkDoc(t, a, tt, "Hover.arcmd", "# Hover\n\nFirst part\n\nSecond part")
	if tt.HasText("添加书签") {
		t.Fatal("the hollow mark shows with no pointer on the page")
	}
	r, ok := tt.Find("文档")
	if !ok {
		t.Fatal("no page")
	}
	// Over the second paragraph: its hollow mark shows, and stays while
	// the pointer goes over to it in the margin.
	var line ui.Rect
	for _, l := range a.doc.ed.Doc.Leaves() {
		if l.Block.ID == ids[2] {
			b, _, _ := a.doc.ed.BoundsForRange(ui.TextInputRange{Start: l.Start, End: l.Start})
			line = b
		}
	}
	tt.MoveTo(ui.Point{X: r.X + line.X + 20, Y: r.Y + line.Y + line.H/2 - a.doc.ed.Scroll.Y()})
	tt.Frame()
	mark, ok := tt.Find("添加书签")
	if !ok {
		t.Fatal("hovering a block shows no hollow mark")
	}
	tt.MoveTo(mark.Center())
	// A native pointer press and release can arrive in separate frames.
	tt.PressButton(mark.Center(), 0, 1)
	tt.ReleaseButton(mark.Center(), 0)
	if a.state.BookmarkIndex(a.doc.space.ID, "Hover.arcmd", ids[2]) < 0 {
		t.Fatalf("the hollow mark added no bookmark: %+v", a.state.Bookmarks)
	}
	if a.doc.dirty() {
		t.Fatal("adding a bookmark edited the document")
	}
	if _, ok := tt.Find("移除书签"); !ok {
		t.Fatal("the mark did not turn solid")
	}
	// Read-only pages take bookmarks too.
	a.doc.ed.SetReadOnly(true)
	tt.Frame()
	solid, ok := tt.Find("移除书签")
	if !ok {
		t.Fatal("a read-only page shows no mark")
	}
	tt.PressButton(solid.Center(), 0, 1)
	tt.ReleaseButton(solid.Center(), 0)
	if len(a.state.Bookmarks) != 0 {
		t.Fatalf("a read-only page kept the bookmark: %+v", a.state.Bookmarks)
	}
}

func TestQuotedListKeepsIndividualBookmarks(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Frame()
	const name = "Quoted.md"
	if err := vault.Write(root(a), name, "# Plan\n\n> Options\n> 1. First\n> 2. Second\n\nAfter"); err != nil {
		t.Fatal(err)
	}
	// Older Markdown imports exposed each item as a top-level block. A
	// fresh import resolves those saved bookmarks by their individual excerpts.
	for i, excerpt := range []string{"First", "Second"} {
		a.state.AddBookmark(space.Bookmark{Space: a.doc.space.ID, Path: name,
			Block: "old-" + excerpt, Excerpt: excerpt, Created: time.Unix(int64(i+1), 0)})
	}
	a.refreshTree()
	a.open(name)
	tt.Advance(350 * time.Millisecond)
	quote := a.doc.ed.Doc.Blocks[1]
	first, second := quote.Children[1], quote.Children[2]
	for _, b := range quote.Children[1:] {
		if _, found := a.marksOf(a.doc)[b.ID]; !found {
			t.Fatalf("saved bookmark for %q did not reattach", b.Text())
		}
		if _, ok := tt.Find("跳到书签 " + b.Text()); !ok {
			t.Fatalf("the outline has no bookmark for %q", b.Text())
		}
	}
	title := a.doc.ed.Doc.Blocks[0]
	a.doc.ed.Engine.ToggleFold(title.ID)
	tt.Frame()
	if a.doc.ed.Engine.HiddenBlocks()[first.ID] != title.ID {
		t.Fatal("folding the heading did not hide its quoted items")
	}
	if err := tt.Click("跳到书签 First"); err != nil {
		t.Fatal(err)
	}
	if got := a.doc.ed.Engine.LeafAt(a.doc.ed.Caret).Block.ID; got != first.ID || a.doc.ed.Engine.IsFolded(title) {
		t.Fatal("the outline did not reveal the bookmarked item")
	}
	a.stepBookmark(1)
	if got := a.doc.ed.Engine.LeafAt(a.doc.ed.Caret).Block.ID; got != second.ID {
		t.Fatal("next bookmark did not reach the second quoted item")
	}
	a.toggleBookmarkAtCaret()
	if len(a.state.Bookmarks) != 1 || a.state.Bookmarks[0].Block != first.ID {
		t.Fatal("toggling one quoted item changed another bookmark")
	}
	tt.Frame()
	surface, ok := tt.Find("文档")
	if !ok {
		t.Fatal("no writing surface")
	}
	line, _, ok := a.doc.ed.BoundsForRange(ui.TextInputRange{Start: a.doc.ed.Caret, End: a.doc.ed.Caret})
	if !ok {
		t.Fatal("no bounds for the second quoted item")
	}
	tt.MoveTo(ui.Point{X: surface.X + line.X + 4, Y: surface.Y + line.Y + line.H/2})
	mark, ok := tt.Find("添加书签")
	if !ok {
		t.Fatal("no margin button for the second quoted item")
	}
	tt.PressButton(mark.Center(), 0, 1)
	tt.ReleaseButton(mark.Center(), 0)
	if a.state.BookmarkIndex(a.doc.space.ID, name, second.ID) < 0 || len(a.state.Bookmarks) != 2 {
		t.Fatal("the margin button did not restore the second bookmark")
	}
}

func TestQuotedListBookmarkSnapshot(t *testing.T) {
	dir := snapshotDir(t, "set ARCMD_SNAPSHOT to render the bookmarked heading and quoted list")
	a, tt := newTestApp(t)
	tt.Resize(1240, 620)
	const name = "测试方案.md"
	const md = "# 附录 D：建议测试顺序\n\n> 这个方式需要固件配合，因为上了电池后，会进入休眠，需要增加唤醒方式。\n> 看后续采用哪种测试方案：\n> 1. 软件修改，恢复光感中断，夹具测试时下针短路该孔位。\n> 2. 软件不修改，夹具下针到复位引脚，测试板子取控制复位脚。\n\n## 上线检查入口\n"
	if err := vault.Write(root(a), name, md); err != nil {
		t.Fatal(err)
	}
	a.refreshTree()
	a.open(name)
	tt.Advance(350 * time.Millisecond)
	surface, ok := tt.Find("文档")
	if !ok {
		t.Fatal("no writing surface")
	}
	line, _, _ := a.doc.ed.BoundsForRange(ui.TextInputRange{})
	tt.MoveTo(ui.Point{X: surface.X + line.X + 10, Y: surface.Y + line.Y + line.H/2})
	mark, ok := tt.Find("添加书签")
	if !ok {
		t.Fatal("no bookmark button beside the heading")
	}
	tt.PressButton(mark.Center(), 0, 1)
	tt.ReleaseButton(mark.Center(), 0)
	if a.state.BookmarkIndex(a.doc.space.ID, name, a.doc.ed.Doc.Blocks[0].ID) < 0 {
		t.Fatal("the heading was not bookmarked")
	}
	tt.MoveTo(ui.Point{})
	tt.Advance(350 * time.Millisecond)
	savePNG(t, filepath.Join(dir, "quoted-list-bookmark.png"), tt)
}

func TestBookmarksPreservedOnInAppCopy(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Frame()
	sp := a.state.ActiveSpace()

	// 1. Legacy .arcmd copy refreshes block IDs; bookmarks and labels must follow.
	ids := bookmarkDoc(t, a, tt, "Guide.arcmd", "# Guide\n\nAlpha section\n\nBeta section")
	focusDocument(a, tt)
	caretOn(a, ids[2])
	tt.Key(ui.Cmd, ui.KeyD)
	tt.Frame()
	a.labelBookmark(sp.ID, "Guide.arcmd", ids[2], "关键段落")

	copiedArcmd, err := a.copyWithResources(sp, "Guide.arcmd", sp, "Journal")
	if err != nil {
		t.Fatalf("copyWithResources(.arcmd) failed: %v", err)
	}
	a.refreshTree()
	a.open(copiedArcmd)
	tt.Frame()
	marks := a.marksOf(a.doc)
	if len(marks) != 1 {
		t.Fatalf("copied .arcmd marks = %+v, want 1", marks)
	}
	foundLabel := ""
	for _, lbl := range marks {
		foundLabel = lbl
	}
	if foundLabel != "关键段落" {
		t.Fatalf("copied .arcmd bookmark label = %q, want %q", foundLabel, "关键段落")
	}

	// 2. Markdown copy into another folder keeps bookmarks via excerpt binding.
	mdRel := "Notes.md"
	if err := vault.Write(root(a), mdRel, "# Notes\n\nFirst para\n\nTarget para\n"); err != nil {
		t.Fatal(err)
	}
	a.refreshTree()
	a.open(mdRel)
	tt.Frame()
	targetID := a.doc.ed.Doc.Blocks[2].ID
	a.toggleBookmark(a.doc, targetID)
	a.labelBookmark(sp.ID, mdRel, targetID, "重要")

	copiedMD, err := a.copyWithResources(sp, mdRel, sp, "Journal")
	if err != nil {
		t.Fatalf("copyWithResources(.md) failed: %v", err)
	}
	a.refreshTree()
	a.open(copiedMD)
	tt.Frame()
	mdMarks := a.marksOf(a.doc)
	if len(mdMarks) != 1 {
		t.Fatalf("copied .md marks = %+v, want 1", mdMarks)
	}
	for id, lbl := range mdMarks {
		if lbl != "重要" {
			t.Fatalf("copied .md label = %q, want %q", lbl, "重要")
		}
		if id != a.doc.ed.Doc.Blocks[2].ID {
			t.Fatalf("copied .md bookmark bound to block %q, want %q", id, a.doc.ed.Doc.Blocks[2].ID)
		}
	}
}

func TestBookmarksPreservedOnOSFileCopy(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Frame()
	sp := a.state.ActiveSpace()

	// Create a Markdown file, bookmark two paragraphs, and save.
	mdContent := "# Report\n\nIntro paragraph\n\nSecond paragraph\n\nThird paragraph\n"
	if err := vault.Write(root(a), "Report.md", mdContent); err != nil {
		t.Fatal(err)
	}
	a.refreshTree()
	a.open("Report.md")
	tt.Frame()
	b1 := a.doc.ed.Doc.Blocks[1].ID
	b2 := a.doc.ed.Doc.Blocks[3].ID
	a.toggleBookmark(a.doc, b1)
	a.toggleBookmark(a.doc, b2)
	a.labelBookmark(sp.ID, "Report.md", b2, "结论")

	// Simulate an OS-level file copy (Finder / Windows Explorer, even with CRLF)
	// into another folder inside the space.
	crlfCopy := strings.ReplaceAll(mdContent, "\n", "\r\n")
	copyPath := filepath.Join(root(a), "Journal", "ReportCopy.md")
	if err := os.WriteFile(copyPath, []byte(crlfCopy), 0o644); err != nil {
		t.Fatal(err)
	}
	a.refreshTree()
	a.open("Journal/ReportCopy.md")
	tt.Frame()

	marks := a.marksOf(a.doc)
	if len(marks) != 2 {
		t.Fatalf("OS-copied file marks = %+v, want 2", marks)
	}
	if lbl, ok := marks[a.doc.ed.Doc.Blocks[3].ID]; !ok || lbl != "结论" {
		t.Fatalf("OS-copied file did not preserve labeled bookmark: %+v", marks)
	}

	// Manually removing all bookmarks on the copy must not re-inherit them on reopen.
	a.toggleBookmark(a.doc, a.doc.ed.Doc.Blocks[1].ID)
	a.toggleBookmark(a.doc, a.doc.ed.Doc.Blocks[3].ID)
	if len(a.marksOf(a.doc)) != 0 {
		t.Fatalf("expected 0 marks after manual removal, got %+v", a.marksOf(a.doc))
	}
	// Close and reopen the copy from scratch.
	a.open("Report.md")
	delete(a.openDocs, place{space: sp.ID, rel: "Journal/ReportCopy.md"})
	a.open("Journal/ReportCopy.md")
	tt.Frame()
	if len(a.marksOf(a.doc)) != 0 {
		t.Fatalf("manually cleared bookmarks re-appeared on reopen: %+v", a.marksOf(a.doc))
	}
}
