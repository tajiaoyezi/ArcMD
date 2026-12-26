package editor

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestStickyTableHeader(t *testing.T) {
	e, tt := newTester("| Name | **Quantity** | Price |\n|---|---|---|\n" + strings.Repeat("| Pear | 4 | 5 |\n", 80) + "\n" + strings.Repeat("After\n\n", 40))
	focus(e, tt)
	id := e.Doc.Blocks[0].ID
	d, _ := e.tableDecoration(id)
	e.Scroll.SetY(d.rows[40] - 300)
	tt.Frame()
	y := e.Scroll.Y()
	bounds, _ := tt.Find("文档")
	point := ui.Point{X: bounds.X + (d.cols[1]+d.cols[2])/2, Y: bounds.Y + y + 34}
	tt.MoveTo(point)
	tt.Frame()
	saveTableFocusSnapshot(t, tt, "sticky-table.png")
	tt.ClickAt(point)
	tt.Frame()
	tt.Advance(time.Second)
	if got := e.Engine.LeafAt(e.Caret).Block; got != e.Doc.Blocks[0].Children[0].Children[1] || e.Scroll.Y() != y {
		t.Fatalf("clicked %q scroll %v want %v", got.Text(), e.Scroll.Y(), y)
	}
	e.Engine.SetTableHeader(id, false)
	e.sync()
	tt.Frame()
	d, _ = e.tableDecoration(id)
	if top, h := e.stickyTableTop(d); top <= d.rect.Y || h != 0 {
		t.Fatalf("expected only bars, got %v %v", top, h)
	}
	point.Y = bounds.Y + e.Scroll.Y() + 9
	tt.MoveTo(point)
	tt.Frame()
	tt.ClickAt(point)
	tt.Frame()
	if !e.tableSel.ok || e.tableSel.rows || e.tableSel.index != 1 {
		t.Fatalf("no-header selection: %+v", e.tableSel)
	}
	tt.Key(0, ui.KeyEscape)
	e.Engine.SetTableHeader(id, true)
	e.sync()
	tt.Frame()
	d, _ = e.tableDecoration(id)
	e.Scroll.SetY(d.rect.Y + d.rect.H - 10)
	tt.Frame()
	if top, h := e.stickyTableTop(d); h <= 0 || top+h != d.rect.Y+d.rect.H {
		t.Fatal("header did not slide out with table")
	}
	e.Scroll.SetY(d.rect.Y + d.rect.H + 30)
	tt.Frame()
	if top, _ := e.stickyTableTop(d); top != d.rect.Y {
		t.Fatal("header outlived table")
	}
}

func saveTableFocusSnapshot(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	if dir := os.Getenv("ARCMD_SNAPSHOT"); dir != "" {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatal(err)
		}
	}
}

func TestStickyHeaderInlineHits(t *testing.T) {
	e, tt := newTester("| [LinkExample](https://example.org) | [[Example]] | #example |\n|---|---|---|\n" + strings.Repeat("| a | b | c |\n", 100))
	focus(e, tt)
	table := e.Doc.Blocks[0]
	d, _ := e.tableDecoration(table.ID)
	for _, pinned := range []bool{false, true} {
		y := (d.rows[0] + d.rows[1]) / 2
		if pinned {
			tt.Key(0, ui.KeyEscape)
			tt.Advance(time.Second)
			if e.linkOpen {
				t.Fatal("link editor did not close")
			}
			e.Scroll.SetY(d.rows[40] - 300)
			tt.Frame()
			top, h := e.stickyTableTop(d)
			if h == 0 || top <= d.rect.Y {
				t.Fatal("header not pinned")
			}
			y = top + h/2
		}
		if e.wikiAtPoint(d.cols[1]+35, y) != "Example" {
			t.Errorf("wiki missed, pinned=%v", pinned)
		}
		if e.tagAtPoint(d.cols[2]+35, y) != "example" {
			t.Errorf("tag missed, pinned=%v", pinned)
		}
		scroll := e.Scroll.Y()
		b, _ := tt.Find("文档")
		p := ui.Point{X: b.X + d.cols[0] + 35, Y: b.Y + y}
		tt.MoveTo(p)
		tt.Advance(450 * time.Millisecond)
		tt.Frame()
		if err := tt.Click("编辑链接"); err != nil {
			t.Fatal(err)
		}
		tt.Advance(time.Second)
		t.Logf("pinned=%v open=%v url=%q scroll=%v -> %v", pinned, e.linkOpen, e.linkURL, scroll, e.Scroll.Y())
		if !e.linkOpen || e.linkURL != "https://example.org" || e.Engine.LeafAt(e.Caret).Block.ID != table.Children[0].Children[0].ID || e.Scroll.Y() != scroll {
			t.Fatalf("pinned=%v open=%v url=%q scroll=%v", pinned, e.linkOpen, e.linkURL, e.Scroll.Y())
		}
	}
}

func TestStickyTableContextMenu(t *testing.T) {
	for _, tc := range []struct {
		name             string
		row, col         int
		wantRow, wantCol bool
	}{
		{"pinned-header", 0, 2, true, false},
		{"pinned-corner", 0, 0, true, true},
		{"body", 60, 2, false, false},
		{"first-column", 60, 0, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, tt := newTester("| A | B | C |\n|---|---|---|\n" + strings.Repeat("| a | b | c |\n", 100))
			focus(e, tt)
			tab := e.Doc.Blocks[0]
			d, _ := e.tableDecoration(tab.ID)
			e.Scroll.SetY(d.rows[60] - 300)
			tt.Frame()
			scroll := e.Scroll.Y()
			b, _ := tt.Find("文档")
			y := (d.rows[tc.row] + d.rows[tc.row+1]) / 2
			if tc.row == 0 {
				top, h := e.stickyTableTop(d)
				if h == 0 || top <= d.rect.Y {
					t.Fatal("expected a pinned header")
				}
				y = top + h/2
			}
			tt.RightClickAt(ui.Point{X: b.X + d.cols[tc.col] + 24, Y: b.Y + y})
			tt.Frame()
			tt.Advance(time.Second)
			if !tt.HasExactText("表格样式") || tt.HasExactText("标题行") != tc.wantRow || tt.HasExactText("标题列") != tc.wantCol {
				t.Fatalf("unexpected menu at (%d,%d): %v", tc.row, tc.col, tt.Texts())
			}
			if e.Scroll.Y() != scroll || e.Engine.LeafAt(e.Caret).Block.ID != tab.Children[tc.row].Children[tc.col].ID {
				t.Fatalf("wrong scroll or target at (%d,%d)", tc.row, tc.col)
			}
			saveTableFocusSnapshot(t, tt, "menu-"+tc.name+".png")
		})
	}
}
