package document

import "testing"

func TestTableDeleteCaret(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		rows                 bool
		at, wantRow, wantCol int
	}{
		{"next row", true, 2, 3, 2},
		{"later row", true, 4, 2, 2},
		{"next column", false, 2, 2, 3},
		{"later column", false, 4, 2, 2},
		{"different row handle", true, 1, 2, 2},
		{"different column handle", false, 1, 2, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			table := Table(5, 5)
			table.Children[2].Children[2].Runs = []Run{{Text: "原🌿文"}}
			table.Children[tc.wantRow].Children[tc.wantCol].Runs = []Run{{Text: "目🌿标"}}
			e := blocks(table)
			from := table.Children[2].Children[2].ID
			want := table.Children[tc.wantRow].Children[tc.wantCol].ID
			check := func(id string, end bool) {
				t.Helper()
				leaf := e.LeafAt(e.Caret)
				pos := leaf.Start + 3
				if end {
					pos = leaf.End
				}
				if leaf.Block.ID != id || e.Anchor != e.Caret || e.Caret != pos {
					t.Fatalf("selection %d:%d in %s, want %d in %s", e.Anchor, e.Caret, leaf.Block.ID, pos, id)
				}
			}
			e.FocusBlock(from)
			e.SetSelection(e.Caret+3, e.Caret+3)
			e.TableDelete(table.ID, tc.rows, tc.at)
			check(want, from != want)
			e.Undo()
			check(from, false)
			e.Redo()
			check(want, from != want)
		})
	}
}

func TestTableDeleteMergedTarget(t *testing.T) {
	table := Table(5, 5)
	e := blocks(table)
	e.MergeCells(table.ID, CellRange{Row0: 2, Col0: 1, Row1: 3, Col1: 2})
	e.FocusBlock(table.Children[1].Children[2].ID)
	anchor := table.Children[2].Children[1].ID
	e.TableDelete(table.ID, true, 1)
	if e.LeafAt(e.Caret).Block.ID != anchor {
		t.Fatal("expected merged anchor")
	}
	next := e.Doc.Blocks[0].Children[2].Children[1].ID
	e.TableDelete(table.ID, true, 1)
	if e.LeafAt(e.Caret).Block.ID != next {
		t.Fatal("expected promoted anchor")
	}
}

func TestTableDeleteCaretOutsideTable(t *testing.T) {
	other, table := Table(4, 4), Table(3, 3)
	e := blocks(other, table)
	e.FocusBlock(other.Children[3].Children[3].ID)
	e.TableDelete(table.ID, true, 1)
	if e.LeafAt(e.Caret).Block.ID != table.Children[2].Children[0].ID {
		t.Fatal("expected first cell on replacement row")
	}
	e.FocusBlock(other.Children[3].Children[3].ID)
	e.TableDelete(table.ID, false, 1)
	if e.LeafAt(e.Caret).Block.ID != table.Children[0].Children[2].ID {
		t.Fatal("expected first cell in replacement column")
	}
}

func TestTableDeleteLastFocusedLine(t *testing.T) {
	for _, rows := range []bool{true, false} {
		table := Table(4, 4)
		e := blocks(table)
		e.FocusBlock(table.Children[3].Children[3].ID)
		want := table.Children[3].Children[2]
		if rows {
			want = table.Children[2].Children[3]
		}
		e.TableDelete(table.ID, rows, 3)
		if e.LeafAt(e.Caret).Block.ID != want.ID {
			t.Fatalf("rows=%v: expected previous line", rows)
		}
	}
}
