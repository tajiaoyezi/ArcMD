package document

import "slices"

// TableLineFocus identifies the active handle and the original selection
// before a structural edit. The indices are immutable across undo and redo.
type TableLineFocus struct {
	TableID      string
	Rows         bool
	Index        int
	Indices      []int
	WithoutCaret bool
}

// HistoryTableLine returns the handle context of the next undo or redo.
func (e *Engine) HistoryTableLine(redo bool) *TableLineFocus {
	stack := e.undo
	if redo {
		stack = e.redo
	}
	if len(stack) == 0 {
		return nil
	}
	return stack[len(stack)-1].tableLine
}

// TableDeleteLines removes lines in the original coordinates as one undo step.
// Reject stale selections as a whole instead of deleting only part of them.
func (e *Engine) TableDeleteLines(id string, rows bool, indices []int) {
	if len(indices) == 0 {
		return
	}
	lines := slices.Clone(indices)
	slices.Sort(lines)
	lines = slices.Compact(lines)
	if len(lines) == 1 {
		e.TableDelete(id, rows, lines[0])
		return
	}
	e.Edit(func() {
		parent, index := e.find(id)
		if parent == nil || (*parent)[index].Kind != "table" {
			return
		}
		table := (*parent)[index]
		count := len(table.Children)
		if !rows {
			count = len(table.Children[0].Children)
		}
		if lines[0] < 0 || lines[len(lines)-1] >= count {
			return
		}
		if len(lines) == count {
			e.removeLeaf(Leaf{Block: table}, true)
			return
		}
		// A handle can target a different line. Keep the cell ID and its
		// text offset even if earlier lines disappear.
		prev := e.LeafAt(e.Caret)
		original, offset := prev.Block.ID, e.Caret-prev.Start
		owner, row, col, _ := e.Doc.CellAt(original)
		if owner != table {
			row, col = 0, 0
		}
		// A deleted caret follows the next survivor at its own gap, which
		// need not be the first gap in a discontiguous selection.
		target := lines[0]
		if owner == table {
			at := col
			if rows {
				at = row
			}
			if before, deleted := slices.BinarySearch(lines, at); deleted {
				target = at - before
			}
		}
		target = min(target, count-len(lines)-1)
		if rows {
			row = target
		} else {
			col = target
		}
		removed := make([]bool, count)
		for _, at := range lines {
			removed[at] = true
		}
		shrinkSpans(table, rows, removed)
		if rows {
			table.Children = keepTableLines(table.Children, removed)
		} else {
			for _, tr := range table.Children {
				tr.Children = keepTableLines(tr.Children, removed)
			}
			for _, at := range lines {
				if at < len(table.Widths) {
					table.TableWidth = max(0, table.TableWidth-table.Widths[at])
				}
			}
			table.Widths = keepTableLines(table.Widths, removed)
		}
		if owner == table {
			if leaf, ok := e.LeafByID(original); ok {
				pos := min(leaf.Start+offset, leaf.End)
				e.SetSelection(pos, pos)
				return
			}
		}
		// Resolve merged cells after their anchors have shifted.
		if cell := tableCellAnchor(table, row, col); cell != nil {
			if leaf, ok := e.LeafByID(cell.ID); ok {
				e.SetSelection(leaf.End, leaf.End)
			}
		}
	})
}
