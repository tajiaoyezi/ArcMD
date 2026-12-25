package editor

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Ciao1019/ArcMD/internal/document"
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
