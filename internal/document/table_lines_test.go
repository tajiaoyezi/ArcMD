package document

import (
	"slices"
	"testing"
)

func TestTableDeleteLines(t *testing.T) {
	for _, rows := range []bool{true, false} {
		table := Table(7, 7)
		table.Widths = []float32{50, 60, 70, 80, 90, 100, 110}
		table.TableWidth = 560
		e := blocks(table)
		cell := table.Children[4].Children[4]
		target := table.Children[4].Children[6]
		if rows {
			target = table.Children[6].Children[4]
		}
		e.FocusBlock(cell.ID)
		before := e.Capture()
		indices := []int{5, 1, 4, 1}
		e.TableDeleteLines(table.ID, rows, indices)
		table = e.Doc.Blocks[0]
		if !slices.Equal(indices, []int{5, 1, 4, 1}) || e.LeafAt(e.Caret).Block.ID != target.ID {
			t.Fatal("wrong neighbor or mutated input")
		}
		if !rows && (!slices.Equal(table.Widths, []float32{50, 70, 80, 110}) || table.TableWidth != 310) {
			t.Fatalf("widths %v total %v", table.Widths, table.TableWidth)
		}
		after := e.Capture()
		e.Undo()
		if !SameDocument(e.Doc, before.Doc) || e.Caret != before.Caret || e.CanUndo() {
			t.Fatal("expected one undo step")
		}
		e.Redo()
		if !SameDocument(e.Doc, after.Doc) || e.Caret != after.Caret {
			t.Fatal("redo did not restore batch")
		}
	}
}

func TestTableDeleteLinesMergedAndAll(t *testing.T) {
	table := Table(6, 3)
	table.Children[1].Children[1].Runs = []Run{{Text: "merged"}}
	e := blocks(table)
	e.MergeCells(table.ID, CellRange{Row0: 1, Row1: 4, Col0: 1, Col1: 1})
	e.TableDeleteLines(table.ID, true, []int{1, 3})
	anchor := e.Doc.Blocks[0].Children[1].Children[1]
	if anchor.Text() != "merged" || anchor.RowSpan != 2 {
		t.Fatal("lost merged content or span")
	}
	before := e.Capture()
	e.TableDeleteLines(table.ID, false, []int{0, 3})
	if !SameDocument(e.Doc, before.Doc) {
		t.Fatal("partial deletion of stale selection")
	}
	e.TableDeleteLines(table.ID, false, []int{0, 2, 1})
	if e.Doc.Blocks[0].Kind != "paragraph" {
		t.Fatal("empty table left behind")
	}
	e.Undo()
	if !SameDocument(e.Doc, before.Doc) {
		t.Fatal("whole table not restored")
	}
}

func TestTableDeleteLinesMergedColumnsAndNestedTable(t *testing.T) {
	cols := Columns()
	table := Table(3, 6)
	cols.Children[0].Children = []*Block{table}
	table.Children[0].Children[1].Runs = []Run{{Text: "title"}}
	table.Children[0].Children[1].ColSpan = 5
	table.Children[0].Children[1].RowSpan = 2
	e := blocks(cols)
	e.TableDeleteLines(table.ID, false, []int{1, 2, 4})
	result := e.Doc.Blocks[0].Children[0].Children[0]
	cell := result.Children[0].Children[1]
	if cell.Text() != "title" || cell.ColSpan != 2 || cell.RowSpan != 2 || cell.ID != table.Children[0].Children[3].ID {
		t.Fatal("wrong merged column anchor")
	}
	e.TableDeleteLines(table.ID, true, []int{0, 1, 2})
	if e.Doc.Blocks[0].Kind != "columns" || e.Doc.Blocks[0].Children[0].Children[0].Kind != "paragraph" {
		t.Fatal("deleting all rows removed surrounding columns")
	}
}

func TestTableLinesFormatMixedAndMerged(t *testing.T) {
	table := Table(5, 5)
	for _, row := range table.Children {
		for i, c := range row.Children {
			c.Runs = []Run{{Text: "text", Style: Style{Bold: i == 1}}}
		}
	}
	e := blocks(table)
	e.MergeCells(table.ID, CellRange{Row0: 1, Row1: 1, Col0: 0, Col1: 1})
	sel := TableLines{Indices: []int{3, 1}}
	before := e.Capture()
	e.ToggleCells(table.ID, sel, "bold")
	if !e.CellsStyle(table.ID, sel).Bold {
		t.Fatal("mixed styles were inverted independently")
	}
	for _, r := range e.Doc.Blocks[0].Children[1].Children[0].Runs {
		if !r.Style.Bold {
			t.Fatal("merged anchor skipped")
		}
	}
	if e.Doc.Blocks[0].Children[0].Children[2].Runs[0].Style.Bold {
		t.Fatal("gap formatted")
	}
	e.Undo()
	if !SameDocument(e.Doc, before.Doc) {
		t.Fatal("one undo failed to restore mixed styles")
	}
	e.SetCellAlign(table.ID, TableLines{Rows: true, Indices: []int{1, 3}}, "center")
	if e.Doc.Blocks[0].Children[2].Children[0].Align != "" {
		t.Fatal("unselected row changed")
	}
	e.Undo()
	if !SameDocument(e.Doc, before.Doc) {
		t.Fatal("alignment was not atomic")
	}
}
