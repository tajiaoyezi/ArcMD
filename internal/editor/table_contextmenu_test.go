package editor

import (
	"strings"
	"testing"

	"github.com/Ciao1019/ArcMD/internal/document"
	"github.com/egoist/mygo/ui"
)

func TestTableHeaderContextMenu(t *testing.T) {
	for _, tc := range []struct {
		name             string
		row, col         int
		scrolled         bool
		wantRow, wantCol bool
	}{
		{"corner", 0, 0, false, true, true},
		{"header", 0, 2, false, true, false},
		{"first-column", 2, 0, false, false, true},
		{"body", 2, 2, false, false, false},
		{"scrolled-body", 60, 2, true, false, false},
		{"scrolled-first-column", 60, 0, true, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, tt := newTester("| A | B | C |\n|---|---|---|\n" + strings.Repeat("| a | b | c |\n", 100))
			focus(e, tt)
			table := e.Doc.Blocks[0]
			d, _ := e.tableDecoration(table.ID)
			if tc.scrolled {
				e.Scroll.SetY(d.rows[60] - 300)
				tt.Frame()
			}
			scroll := e.Scroll.Y()
			b, _ := tt.Find("文档")
			y := (d.rows[tc.row] + d.rows[tc.row+1]) / 2
			tt.RightClickAt(ui.Point{X: b.X + (d.cols[tc.col]+d.cols[tc.col+1])/2, Y: b.Y + y})
			tt.Frame()
			if !tt.HasText("选中单元格") || !tt.HasText("表格样式") || tt.HasExactText("标题行") != tc.wantRow || tt.HasExactText("标题列") != tc.wantCol {
				t.Fatalf("unexpected menu: %v", tt.Texts())
			}
			if e.Scroll.Y() != scroll {
				t.Fatal("context menu scrolled table")
			}
		})
	}
}

func TestTableHeaderContextMenuSelection(t *testing.T) {
	for _, kind := range []string{"row", "column", "cells", "text"} {
		t.Run(kind, func(t *testing.T) {
			e, tt := newTester("| A | B | C |\n|---|---|---|\n| alpha | beta | gamma |\n| a | b | c |")
			focus(e, tt)
			table := e.Doc.Blocks[0]
			d, _ := e.tableDecoration(table.ID)
			b, _ := tt.Find("文档")
			switch kind {
			case "row", "column":
				r := rowBar(d, 0)
				if kind == "column" {
					r = columnBar(d, 0)
				}
				point := ui.Point{X: b.X + r.X + r.W/2, Y: b.Y + r.Y + r.H/2}
				tt.MoveTo(point)
				tt.ClickAt(point)
				tt.Frame()
				if !e.tableSel.ok || e.tableSel.rows != (kind == "row") {
					t.Fatal("expected line selection")
				}
			case "cells":
				a, _ := e.Engine.LeafByID(table.Children[1].Children[1].ID)
				z, _ := e.Engine.LeafByID(table.Children[2].Children[2].ID)
				e.SetSelection(a.Start, z.End)
			case "text":
				leaf, _ := e.Engine.LeafByID(table.Children[1].Children[1].ID)
				e.SetSelection(leaf.Start, leaf.End)
			}
			tt.RightClickAt(ui.Point{X: b.X + d.cols[0] + 30, Y: b.Y + (d.rows[0]+d.rows[1])/2})
			tt.Frame()
			if !tt.HasText("表格样式") || tt.HasExactText("标题行") != (kind == "text") || tt.HasExactText("标题列") != (kind == "text") {
				t.Fatalf("unexpected menu: %v", tt.Texts())
			}
		})
	}
}

func TestTableHeaderContextMenuReenable(t *testing.T) {
	e, tt := newTester("| A | B |\n|---|---|\n| a | b |")
	focus(e, tt)
	table := e.Doc.Blocks[0]
	for _, step := range []struct {
		row, col         int
		label            string
		wantRow, wantCol bool
	}{
		{0, 1, "标题行", false, false},
		{1, 0, "标题列", false, true},
		{1, 0, "标题列", false, false},
		{0, 1, "标题行", true, false},
	} {
		d, _ := e.tableDecoration(table.ID)
		b, _ := tt.Find("文档")
		tt.RightClickAt(ui.Point{X: b.X + d.cols[step.col] + 24, Y: b.Y + d.rows[step.row] + 15})
		tt.Frame()
		if err := tt.Click(step.label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if document.TableHasHeader(table) != step.wantRow || document.TableHasHeaderCol(table) != step.wantCol {
			t.Fatalf("unexpected header state after %+v", step)
		}
	}
}

func TestTableHeaderContextMenuMerged(t *testing.T) {
	e, tt := newTester("| A | B |\n|---|---|\n| a | b |")
	focus(e, tt)
	table := e.Doc.Blocks[0]
	e.Engine.MergeCells(table.ID, document.CellRange{Row1: 1, Col1: 0})
	e.sync()
	tt.Frame()
	d, _ := e.tableDecoration(table.ID)
	b, _ := tt.Find("文档")
	tt.RightClickAt(ui.Point{X: b.X + d.cols[0] + 24, Y: b.Y + d.rows[1] + 15})
	tt.Frame()
	if tt.HasExactText("标题行") || !tt.HasExactText("标题列") {
		t.Fatalf("expected only the column toggle in the lower half: %v", tt.Texts())
	}
}
