package editor

import (
	"slices"

	"github.com/Ciao1019/ArcMD/internal/document"
)

// A line set stores disjoint indices in ascending order. Treat the slice
// as immutable so toolbar snapshots can safely share the selection.
type tableLineSet struct {
	anchor  int
	indices []int
}

func (sel tableSelection) indices() []int {
	if sel.multi != nil {
		return sel.multi.indices
	}
	return []int{sel.index}
}

func (sel tableSelection) intersects(start, span int) bool {
	if sel.multi == nil {
		return sel.index >= start && sel.index < start+span
	}
	lines := sel.multi.indices
	i, _ := slices.BinarySearch(lines, start)
	return i < len(lines) && lines[i] < start+span
}

func (sel tableSelection) matches(id string, rows bool, index int) bool {
	return sel.ok && sel.id == id && sel.rows == rows && sel.intersects(index, 1)
}

func (e *Editor) captureTableLine() *document.TableLineFocus {
	s := e.tableSel
	if !s.ok {
		return nil
	}
	line := &document.TableLineFocus{TableID: s.id, Rows: s.rows, Index: s.index, WithoutCaret: s.withoutCaret}
	if s.multi != nil {
		line.Indices = slices.Clone(s.multi.indices)
	}
	return line
}

func (e *Editor) restoreTableLine(line *document.TableLineFocus) {
	table := e.Engine.BlockByID(line.TableID)
	if table == nil || len(table.Children) == 0 {
		return
	}
	e.reveal = false
	e.tableSel = tableSelection{}
	e.clearTableCellSel()
	// A surviving editing position can be resumed when it comes back
	// into view. Until then it must not receive input or pull the page up.
	leaf := e.Engine.LeafAt(e.Caret)
	if !line.WithoutCaret && e.Anchor == e.Caret && leaf.Owner == line.TableID && leaf.Block.Kind == "cell" {
		if e.visibleTableCaret(line.TableID) {
			return
		}
		e.tableCellSel = tableCellSelection{id: line.TableID, cellID: leaf.Block.ID, ok: true, focusOnly: true}
	}
	// The redo snapshot may contain a text range selected after the edit.
	if e.Anchor != e.Caret {
		e.SetSelection(e.Caret, e.Caret)
	}
	s := tableSelection{id: line.TableID, rows: line.Rows, index: line.Index, ok: true}
	if len(line.Indices) > 1 {
		s.multi = &tableLineSet{indices: line.Indices}
	}
	// Restored handles are passive. Repeating Backspace must not delete
	// restored lines or edit the unrelated text behind the marker.
	e.tableHint = s
}
