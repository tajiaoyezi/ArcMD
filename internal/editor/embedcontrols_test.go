package editor

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/dbview"
	"github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/pdfdoc"
	"github.com/egoist/mygo/ui"
)

// Rows of a long page are laid out as they come into view, which moves what is
// below them. The buttons over the boards and the foot of the page go along.
func TestEmbedsAndFooterOfALongPageWhileScrolling(t *testing.T) {
	doc := &document.Document{}
	for i := range 900 {
		b := document.NewBlock("paragraph", strings.Repeat("一段有好几行的文字，mixed with a few words. ", 1+i%9))
		doc.Blocks = append(doc.Blocks, b)
		if i%12 == 5 {
			doc.Blocks = append(doc.Blocks, &document.Block{Kind: "image", ID: fmt.Sprintf("board-%d", i), URL: fmt.Sprintf("board-%d.excalidraw.svg", i)})
		}
	}
	e, tt, _, _ := newChangesTester(doc, false, 900, 700, func(o *Options) { o.Footer = func() { ui.Text("page footer") } })
	if !e.shouldVirtualize() {
		t.Fatal("the page is not long enough")
	}
	boards, footers := 0, 0
	for step := range 200 {
		by := float32(260)
		if step == 100 {
			by = 90000 // over many rows nobody has seen, to the end of the page
		} else if step > 100 {
			by = -260
		}
		tt.Wheel(ui.Point{X: 450, Y: 350}, 0, by, false, 0)
		tt.Frame()
		tt.Frame()
		if want := e.footerTop() - e.Scroll.Y(); want < 700 {
			if got, ok := tt.Find("page footer"); !ok || abs32(got.Y-want) > 1 {
				t.Fatalf("step %d: the footer is at %v (%v), its place at %v", step, got.Y, ok, want)
			}
			footers++
		}
		for i := range e.visibleRows(0) {
			r := e.indexedRow(i)
			want := r.boardRect.Y - e.Scroll.Y()
			if r.boardRect.W == 0 || want < 0 || want+r.boardRect.H > 700 {
				continue
			}
			got, ok := tt.AccessByRole(ui.RoleButton, "手绘白板: "+r.leaf.Block.URL)
			if !ok || abs32(got.Bounds.Y-want) > 1 {
				t.Fatalf("step %d: the button of %s is at %v (%v), its place at %v", step, r.leaf.Block.URL, got.Bounds.Y, ok, want)
			}
			boards++
		}
	}
	if boards < 50 || footers == 0 {
		t.Fatalf("only %d boards and %d footers were in view", boards, footers)
	}
}

// Lines pasted above an embedded file push it down. At rest their
// controls are there too, and a click where they were goes into the new lines.
func TestEmbedsBelowPastedLines(t *testing.T) {
	db := database.NewDefault("Board", database.SourceConfig{Type: database.SourceInline})
	db.InlineRows = []*database.Record{{ID: "rec_1", Title: "A record"}}
	store := database.NewStore("", "board.db.md", db)
	_, pdf := buildTestPDF(t)
	for _, c := range []struct{ name, embed, label string }{
		{"whiteboard", "![](board.excalidraw.svg)", "手绘白板: board.excalidraw.svg"},
		{"PDF", "![](spec.pdf)", "PDF: spec.pdf"},
		{"database", FormatDatabaseEmbed(DatabaseEmbedSpec{Target: "board.db.md", ViewID: "view_table", Height: 300}, ""), ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			e, tt, _, _ := newChangesTester(ImportMarkdown("First\n\n"+c.embed+"\n\nLast\n"), false, 900, 900, func(o *Options) {
				o.LoadPDF = func(string) (*pdfdoc.Document, uint64, error) { return pdf, 1, nil }
				o.LoadDatabase = func(string) (*database.Store, dbview.Options, uint64, error) { return store, dbview.Options{}, 1, nil }
			})
			tt.SetReduceMotion(false)
			frames := func() {
				for range 60 {
					tt.Advance(16 * time.Millisecond)
					tt.Frame()
				}
			}
			// The place of the block and of what the user sees and clicks.
			places := func() (block, control float32) {
				for i := range e.rows {
					if r := e.indexedRow(i); r.boardRect.W > 0 {
						block = r.boardRect.Y - e.Scroll.Y()
					} else if r.pdfRect.W > 0 {
						block = r.pdfRect.Y - e.Scroll.Y()
					} else if r.dbRect.W > 0 {
						block = r.dbRect.Y - e.Scroll.Y()
					}
				}
				got, ok := tt.Find("A record")
				if c.label != "" {
					el, found := tt.AccessByRole(ui.RoleButton, c.label)
					got, ok = el.Bounds, found
				}
				if !ok {
					t.Fatalf("no controls in %q", tt.Texts())
				}
				return block, got.Y
			}
			frames()
			block, control := places()
			e.SetSelection(5, 5)
			e.Focus()
			frames()
			tt.SetClipboard(strings.Repeat("\n\nA pasted line", 6))
			tt.Key(ui.Cmd, ui.KeyV)
			frames()
			nowBlock, nowControl := places()
			if nowBlock < block+100 || abs32((nowControl-nowBlock)-(control-block)) > 1 {
				t.Fatalf("the block went from %v to %v, its controls from %v to %v", block, nowBlock, control, nowControl)
			}
			tt.ClickAt(ui.Point{X: e.padding + 20, Y: block + 12})
			frames()
			tt.Type("x")
			frames()
			if above, _, ok := strings.Cut(e.Doc.PlainText(), "x"); !ok || strings.Contains(above, "Last") || strings.Count(above, "A pasted line") == 6 {
				t.Fatalf("typed into %q", e.Doc.PlainText())
			}
		})
	}
}
