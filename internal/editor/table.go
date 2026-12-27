package editor

// Tables show bars above their columns and left of their rows: a press on
// a bar selects its row or column and shows a toolbar to insert beside it
// or delete it; dragging a row bar reorders rows with live sliding neighbors;
// a "+" pin on a boundary previews a dashed seam and inserts a line there.

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/Ciao1019/ArcMD/internal/canvasinput"
	"github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	// tableBar is the thickness of the bars; tableBarGap parts them from
	// the grid.
	tableBar         = 10
	tableBarGap      = 4
	tableStickyInset = tableBar + tableBarGap + 4
)

// tableSelection is a selected row or column of a table.
type tableSelection struct {
	multi *tableLineSet

	id    string
	rows  bool
	index int
	ok    bool

	withoutCaret bool
}

// tableCellSelection is an explicitly selected single table cell (ordinary or merged).
type tableCellSelection struct {
	focusOnly bool

	id     string
	cellID string
	ok     bool
}

type tableRowDrag struct {
	id      string
	from    int
	to      int
	startY  float32
	y       float32
	holding bool
	active  bool
}

type tableColDrag struct {
	id      string
	from    int
	to      int
	startX  float32
	x       float32
	holding bool
	active  bool
}

// columnBar and rowBar are the bar segments of column or row i.
func columnBar(d decoration, i int) ui.Rect {
	return ui.Rect{X: d.cols[i], Y: d.rect.Y - tableBarGap - tableBar, W: d.cols[i+1] - d.cols[i], H: tableBar}
}
func rowBar(d decoration, i int) ui.Rect {
	return ui.Rect{X: d.rect.X - tableBarGap - tableBar, Y: d.rows[i], W: tableBar, H: d.rows[i+1] - d.rows[i]}
}

// pin is the "+" on boundary k of the column bar (cols) or the row bar.
func pin(d decoration, cols bool, k int) ui.Rect {
	if cols {
		return ui.Rect{X: d.cols[k] - 8, Y: d.rect.Y - tableBarGap - tableBar/2 - 8, W: 16, H: 16}
	}
	return ui.Rect{X: d.rect.X - tableBarGap - tableBar/2 - 8, Y: d.rows[k] - 8, W: 16, H: 16}
}

// barsShown reports whether table d shows its bars: under the pointer,
// holding the caret, dragging a row/column, or with a line selected.
func (e *Editor) barsShown(d decoration) bool {
	if e.tableDrag.active && e.tableDrag.id == d.id {
		return true
	}
	if e.tableColDrag.active && e.tableColDrag.id == d.id {
		return true
	}
	if e.resizing != nil && e.resizing.id == d.id {
		return true
	}
	if e.tableHint.ok && e.tableHint.id == d.id {
		return true
	}
	if e.tableSel.ok && e.tableSel.id == d.id {
		return true
	}
	if e.tableCellSel.ok && e.tableCellSel.id == d.id {
		return true
	}
	if e.focused && e.Engine.LeafAt(e.Caret).Owner == d.id {
		return true
	}
	return e.hovered(ui.Rect{X: d.rect.X - 24, Y: d.rect.Y - 24, W: d.rect.W + 24, H: d.rect.H + 24}, 0)
}

// stickyTableTop returns the displayed first-row Y and pinned height in
// document coordinates. The table bottom pushes the header out of view.
func (e *Editor) stickyTableTop(d decoration) (float32, float32) {
	top := d.rect.Y
	if e.printing || e.viewport <= 0 || len(d.rows) < 3 || e.dragID != "" {
		return top, 0
	}
	h := float32(0)
	if d.hasHeaderRow {
		h = d.rows[1] - d.rows[0]
		// A tall header must not prevent access to the body.
		if h > e.viewport/2 {
			h = 0
		}
	}
	inset := float32(0)
	if !e.ReadOnly && (h > 0 || e.barsShown(d)) {
		inset = tableStickyInset
	}
	if h == 0 && inset == 0 {
		return top, 0
	}
	y := min(e.Scroll.Y()+inset, top+d.rect.H-h)
	if y <= top || y+h <= e.Scroll.Y() {
		return top, 0
	}
	return y, h
}

func (e *Editor) behindTableHeader(d decoration, y float32) bool {
	top, h := e.stickyTableTop(d)
	return top > d.rect.Y && y >= e.Scroll.Y() && y < top+h
}

// Keep a body caret clear of the pinned row when scrolling it into view.
func (e *Editor) caretTopMargin() float32 {
	const margin = 20
	cr := e.rowAt(e.Caret)
	if cr == nil || cr.leaf.Block.Kind != "cell" {
		return margin
	}
	d, ok := e.tableDecoration(cr.leaf.Owner)
	if !ok || cr.rect.Y <= d.rect.Y {
		return margin
	}
	if top, h := e.stickyTableTop(d); top > d.rect.Y {
		return max(margin, top+h-e.Scroll.Y()+4)
	}
	return margin
}

// headerPoint maps the pinned copy back to the original editable cells.
func (e *Editor) headerPoint(x, y float32) float32 {
	if y > e.Scroll.Y()+e.viewport/2+tableStickyInset {
		return y
	}
	for i := range e.decorationSpace.between(y-1, y+1) {
		d := e.indexedDecoration(i)
		if d.kind != "table" || x < d.rect.X || x > d.rect.X+d.rect.W {
			continue
		}
		top, h := e.stickyTableTop(*d)
		if h > 0 && y >= top && y < top+h {
			return d.rect.Y + (y - top)
		}
	}
	return y
}

func (e *Editor) columnControls(d decoration) decoration {
	d.rect.Y, _ = e.stickyTableTop(d)
	return d
}

// hoveredPin is the boundary pin under the pointer, if any.
func (e *Editor) hoveredPin(d decoration) (cols bool, k int, ok bool) {
	p := e.pointer
	if !e.pointerInside || e.dragging || e.tableDrag.holding || e.tableColDrag.holding || e.resizing != nil {
		return false, 0, false
	}
	near := func(r ui.Rect) bool { return p.X >= r.X && p.X <= r.X+r.W && p.Y >= r.Y && p.Y <= r.Y+r.H }
	controls := e.columnControls(d)
	for k := range d.cols {
		if near(pin(controls, true, k)) {
			return true, k, true
		}
	}
	if e.behindTableHeader(d, p.Y) {
		return false, 0, false
	}
	for k := range d.rows {
		if near(pin(d, false, k)) {
			return false, k, true
		}
	}
	return false, 0, false
}

// selectedLine is the table selection's decoration, if it still exists.
func (e *Editor) selectedLine() (decoration, bool) {
	if !e.tableSel.ok {
		return decoration{}, false
	}
	if di, ok := e.decorationIDs[e.tableSel.id]; ok {
		d := *e.indexedDecoration(di)
		if d.kind == "table" {
			n := len(d.cols) - 1
			if e.tableSel.rows {
				n = len(d.rows) - 1
			}
			lines := e.tableSel.indices()
			if lines[0] >= 0 && lines[len(lines)-1] < n {
				return d, true
			}
		}
	}
	e.tableSel = tableSelection{}
	return decoration{}, false
}

func findParentBlocks(list *[]*document.Block, id string) (*[]*document.Block, int) {
	for i, b := range *list {
		if b.ID == id {
			return list, i
		}
		if b.Kind == "columns" || b.Kind == "column" {
			if p, idx := findParentBlocks(&b.Children, id); p != nil {
				return p, idx
			}
		}
	}
	return nil, -1
}

func (e *Editor) tableDecoration(id string) (decoration, bool) {
	if di, ok := e.decorationIDs[id]; ok {
		d := *e.indexedDecoration(di)
		if d.kind == "table" && d.id == id {
			return d, true
		}
	}
	return decoration{}, false
}

// tableDragShift returns the target vertical displacement for rowIdx while
// dragging another row in the same table.
func (e *Editor) tableDragShift(tableID string, rowIdx int) float32 {
	if !e.tableDrag.active || e.tableDrag.id != tableID || e.tableDrag.from == e.tableDrag.to {
		return 0
	}
	d, ok := e.tableDecoration(tableID)
	if !ok || e.tableDrag.from < 0 || e.tableDrag.from >= len(d.rows)-1 {
		return 0
	}
	dragH := d.rows[e.tableDrag.from+1] - d.rows[e.tableDrag.from]
	if e.tableDrag.from < e.tableDrag.to && rowIdx > e.tableDrag.from && rowIdx <= e.tableDrag.to {
		return -dragH
	}
	if e.tableDrag.to < e.tableDrag.from && rowIdx >= e.tableDrag.to && rowIdx < e.tableDrag.from {
		return dragH
	}
	return 0
}

func (e *Editor) tableDragLandingY(d decoration) float32 {
	from, to := e.tableDrag.from, e.tableDrag.to
	if from < 0 || from >= len(d.rows)-1 || to < 0 || to >= len(d.rows)-1 {
		return d.rect.Y
	}
	dragH := d.rows[from+1] - d.rows[from]
	if to <= from {
		return d.rows[to]
	}
	return d.rows[to+1] - dragH
}

// tableColDragShift returns the target horizontal displacement for colIdx while
// dragging another column in the same table.
func (e *Editor) tableColDragShift(tableID string, colIdx int) float32 {
	if !e.tableColDrag.active || e.tableColDrag.id != tableID || e.tableColDrag.from == e.tableColDrag.to {
		return 0
	}
	d, ok := e.tableDecoration(tableID)
	if !ok || e.tableColDrag.from < 0 || e.tableColDrag.from >= len(d.cols)-1 {
		return 0
	}
	dragW := d.cols[e.tableColDrag.from+1] - d.cols[e.tableColDrag.from]
	if e.tableColDrag.from < e.tableColDrag.to && colIdx > e.tableColDrag.from && colIdx <= e.tableColDrag.to {
		return -dragW
	}
	if e.tableColDrag.to < e.tableColDrag.from && colIdx >= e.tableColDrag.to && colIdx < e.tableColDrag.from {
		return dragW
	}
	return 0
}

func (e *Editor) tableColDragLandingX(d decoration) float32 {
	from, to := e.tableColDrag.from, e.tableColDrag.to
	if from < 0 || from >= len(d.cols)-1 || to < 0 || to >= len(d.cols)-1 {
		return d.rect.X
	}
	dragW := d.cols[from+1] - d.cols[from]
	if to <= from {
		return d.cols[to]
	}
	return d.cols[to+1] - dragW
}

// computeTableColResize computes updated pixel column widths and total width
// for a table column drag in Excel/Feishu pixel mode: dragging an interior
// border resizes the left column and adjusts total table width until maxTableW
// is reached, after which further widening squeezes the adjacent right column;
// dragging the right outer edge resizes the last column and total table width.
func computeTableColResize(r *columnHandle, resizeX float32, movedFar bool) (widths []float32, totalW float32, delta float32, squeezed bool, snapped bool) {
	if r == nil || r.col < 0 || r.col >= len(r.widths) {
		return nil, 0, 0, false, false
	}
	widths = append([]float32(nil), r.widths...)
	cols := len(widths)
	c := r.col
	raw := resizeX - r.x
	maxW := max(r.width, r.maxTableW)
	if maxW <= 0 {
		maxW = r.width
	}
	lo := 48 - widths[c]
	if c == cols-1 {
		hi := max(0, maxW-r.width)
		if r.bodyW > 0 {
			bodyDelta := r.bodyW - r.width
			if bodyDelta >= lo && bodyDelta <= hi && abs32(raw-bodyDelta) <= 6 && (abs32(bodyDelta) > 1 || movedFar) {
				delta = bodyDelta
				snapped = true
			}
		}
		if !snapped {
			delta = max(lo, min(raw, hi))
		}
		widths[c] += delta
		totalW = r.width + delta
		return widths, totalW, delta, false, snapped
	}
	room := max(0, maxW-r.width)
	squeezeMax := max(0, widths[c+1]-48)
	hi := room + squeezeMax
	if room <= 0.5 {
		// At max width, dragging interior seam squeezes the right neighbor;
		// keep magnetic snap when both adjacent columns become equal.
		equalDelta := (widths[c+1] - widths[c]) * 0.5
		if equalDelta >= lo && equalDelta <= hi && abs32(raw-equalDelta) <= 6 && (abs32(equalDelta) > 1 || movedFar) {
			delta = equalDelta
			snapped = true
		}
	} else {
		if r.bodyW > 0 {
			bodyDelta := r.bodyW - r.width
			if bodyDelta >= lo && bodyDelta <= room && abs32(raw-bodyDelta) <= 6 && (abs32(bodyDelta) > 1 || movedFar) {
				delta = bodyDelta
				snapped = true
			}
		}
		if !snapped {
			equalDelta := widths[c+1] - widths[c]
			if equalDelta >= lo && equalDelta <= room && abs32(raw-equalDelta) <= 6 && (abs32(equalDelta) > 1 || movedFar) {
				delta = equalDelta
				snapped = true
			}
		}
	}
	if !snapped {
		delta = max(lo, min(raw, hi))
	}
	widths[c] += delta
	if delta > room {
		squeeze := delta - room
		widths[c+1] -= squeeze
		totalW = maxW
		squeezed = true
	} else {
		totalW = r.width + delta
	}
	return widths, totalW, delta, squeezed, snapped
}

func roundTablePixelWidths(widths []float32) ([]float32, float32) {
	out := make([]float32, len(widths))
	var total float32
	for i, w := range widths {
		rw := float32(math.Round(float64(max(48, w))))
		out[i] = rw
		total += rw
	}
	return out, total
}

func computeTableRowResize(r *columnHandle, resizeY float32) (newH float32, delta float32) {
	if r == nil {
		return 0, 0
	}
	minH := max(float32(28), r.minSize)
	raw := resizeY - r.y
	lo := minH - r.h
	hi := float32(1000) - r.h
	delta = max(lo, min(raw, hi))
	return r.h + delta, delta
}

func tableHasCustomRowHeight(table *document.Block) bool {
	if table == nil || table.Kind != "table" {
		return false
	}
	for _, row := range table.Children {
		if row != nil && row.RowHeight > 0 {
			return true
		}
	}
	return false
}

func tableResetSizeLabel(table *document.Block) string {
	if tableHasCustomRowHeight(table) {
		return i18n.T("恢复自动宽高")
	}
	return i18n.T("恢复自动列宽")
}

func clampedResizeDelta(r *columnHandle, resizeX float32, movedFar bool) (delta float32, snapped bool) {
	delta, snapped, _ = clampedResizeDeltaEx(r, resizeX, movedFar)
	return delta, snapped
}

func clampedResizeDeltaEx(r *columnHandle, resizeX float32, movedFar bool) (delta float32, snapped bool, equalSnap bool) {
	if r == nil || r.col < 0 || r.col+1 >= len(r.widths) {
		return 0, false, false
	}
	raw := resizeX - r.x
	lo := 48 - r.widths[r.col]
	hi := r.widths[r.col+1] - 48
	if r.isImageRow && len(r.equalWidths) == len(r.widths) {
		allOthersEqual := true
		for k := range r.widths {
			if k == r.col || k == r.col+1 {
				continue
			}
			if abs32(r.widths[k]-r.equalWidths[k]) > 1.5 {
				allOthersEqual = false
				break
			}
		}
		if allOthersEqual {
			eqDelta := r.equalWidths[r.col] - r.widths[r.col]
			if eqDelta >= lo && eqDelta <= hi && abs32(raw-eqDelta) <= 6 && (abs32(eqDelta) > 1 || movedFar) {
				return eqDelta, true, true
			}
		} else {
			pairEq := r.equalWidths[r.col] + r.equalWidths[r.col+1]
			if pairEq > 0 {
				pairW := r.widths[r.col] + r.widths[r.col+1]
				localW0 := pairW * r.equalWidths[r.col] / pairEq
				localDelta := localW0 - r.widths[r.col]
				if localDelta >= lo && localDelta <= hi && abs32(raw-localDelta) <= 6 && (abs32(localDelta) > 1 || movedFar) {
					return localDelta, true, false
				}
			}
		}
	}
	equalDelta := (r.widths[r.col+1] - r.widths[r.col]) * 0.5
	if equalDelta >= lo && equalDelta <= hi && abs32(raw-equalDelta) <= 6 && (abs32(equalDelta) > 1 || movedFar) {
		return equalDelta, true, false
	}
	return max(lo, min(raw, hi)), false, false
}

func (e *Editor) tableDragPointer(ev canvasinput.Event) bool {
	if e.tableColDrag.holding {

		switch ev.Kind {
		case canvasinput.PointerMove:
			e.tableColDrag.x = ev.X
			if !e.tableColDrag.active && abs32(ev.X-e.tableColDrag.startX) > 4 {
				e.tableColDrag.active = true
				e.leaveLineForTableGesture()
			}
			if e.tableColDrag.active {
				if d, ok := e.tableDecoration(e.tableColDrag.id); ok && len(d.cols) >= 3 {
					n := len(d.cols) - 1
					target := n - 1
					for i := 0; i < n; i++ {
						if ev.X < d.cols[i+1] {
							target = i
							break
						}
					}
					e.tableColDrag.to = target
				}
			}
			return true
		case canvasinput.PointerUp:
			drag := e.tableColDrag
			e.tableColDrag = tableColDrag{}
			if drag.active && drag.from != drag.to {
				if d, ok := e.tableDecoration(drag.id); ok && e.motion.tableCols != nil {
					if tb := e.blockByID(drag.id); tb != nil && len(tb.Children) > 0 && len(tb.Children[0].Children)+1 == len(d.cols) {
						dragW := d.cols[drag.from+1] - d.cols[drag.from]
						for i, cell := range tb.Children[0].Children {
							shift := float32(0)
							if i == drag.from {
								shift = drag.x - drag.startX
							} else if drag.from < drag.to && i > drag.from && i <= drag.to {
								shift = -dragW
							} else if drag.to < drag.from && i >= drag.to && i < drag.from {
								shift = dragW
							}
							if s, ok := e.motion.tableCols[cell.ID]; ok {
								s.laidX += shift
								e.motion.tableCols[cell.ID] = s
							}
						}
					}
				}
				e.Engine.MoveTableColumn(drag.id, drag.from, drag.to)
				e.sync()
				e.Focus()
			}
			return true
		}
		return false
	}
	if !e.tableDrag.holding {
		return false
	}
	switch ev.Kind {
	case canvasinput.PointerMove:
		e.tableDrag.y = ev.Y
		if !e.tableDrag.active && abs32(ev.Y-e.tableDrag.startY) > 4 {
			e.tableDrag.active = true
			e.leaveLineForTableGesture()
		}
		if e.tableDrag.active {
			if d, ok := e.tableDecoration(e.tableDrag.id); ok && len(d.rows) >= 3 {
				n := len(d.rows) - 1
				target := n - 1
				for i := 0; i < n; i++ {
					if ev.Y < d.rows[i+1] {
						target = i
						break
					}
				}
				e.tableDrag.to = target
			}
		}
		return true
	case canvasinput.PointerUp:
		drag := e.tableDrag
		e.tableDrag = tableRowDrag{}
		if drag.active && drag.from != drag.to {
			if d, ok := e.tableDecoration(drag.id); ok && e.motion.tableRows != nil {
				if tb := e.blockByID(drag.id); tb != nil && len(tb.Children)+1 == len(d.rows) {
					for i, tr := range tb.Children {
						shift := float32(0)
						if i == drag.from {
							shift = drag.y - drag.startY
						} else if drag.from < drag.to && i > drag.from && i <= drag.to {
							shift = -(d.rows[drag.from+1] - d.rows[drag.from])
						} else if drag.to < drag.from && i >= drag.to && i < drag.from {
							shift = d.rows[drag.from+1] - d.rows[drag.from]
						}
						if s, ok := e.motion.tableRows[tr.ID]; ok {
							s.laidY += shift
							e.motion.tableRows[tr.ID] = s
						}
					}
				}
			}
			e.Engine.MoveTableRow(drag.id, drag.from, drag.to)
			e.sync()
			e.Focus()
		}
		return true
	}
	return false
}

// cellEnter handles Enter inside a table cell: moves down to the same column,
// appends a new row at the bottom, or exits out of a trailing empty row.
func (e *Editor) cellEnter() bool {
	if e.ReadOnly || e.Anchor != e.Caret {
		return false
	}
	leaf := e.Engine.LeafAt(e.Caret)
	if leaf.Block.Kind != "cell" {
		return false
	}
	table, rowIdx, colIdx, ok := e.Engine.CellAt(leaf.Block.ID)
	if !ok || table == nil || len(table.Children) == 0 {
		return false
	}
	spanCols, spanRows := document.Span(leaf.Block)
	nextRow := rowIdx + spanRows

	focusCellAt := func(t *document.Block, r, c int) bool {
		if r < 0 || r >= len(t.Children) || len(t.Children[r].Children) == 0 {
			return false
		}
		c = max(0, min(c, len(t.Children[r].Children)-1))
		target := t.Children[r].Children[c]
		for ci := c; ci >= 0 && target.ColSpan < 0; ci-- {
			target = t.Children[r].Children[ci]
		}
		for ri := r; ri >= 0 && target.RowSpan < 0; ri-- {
			target = t.Children[ri].Children[min(c, len(t.Children[ri].Children)-1)]
		}
		if l, ok := e.Engine.LeafByID(target.ID); ok {
			e.SetSelection(l.End, l.End)
			e.reveal = true
			return true
		}
		return false
	}

	if nextRow < len(table.Children) {
		return focusCellAt(table, nextRow, colIdx)
	}

	// Enter on a blank trailing data row (from any column) exits the table
	// cleanly into a paragraph below, trimming the extra blank row when more
	// than one data row exists and no vertical merge spans into it.
	if rowIdx >= 1 {
		covered := document.CoveredCells(table)
		rowEmpty := true
		for _, cell := range table.Children[rowIdx].Children {
			if covered[cell] {
				continue
			}
			if tableCellHasContent(cell) {
				rowEmpty = false
				break
			}
		}
		if rowEmpty {
			tableID := table.ID
			trimTrailing := len(table.Children) > 2 && !tableRowHasIncomingSpan(table, rowIdx)
			e.Engine.Edit(func() {
				if trimTrailing {
					e.Engine.TableDelete(tableID, true, rowIdx)
				}
				if parent, idx := findParentBlocks(&e.Doc.Blocks, tableID); parent != nil {
					next := document.NewBlock("paragraph", "")
					*parent = slices.Insert(*parent, idx+1, next)
					e.Engine.FocusBlock(next.ID)
				}
			})
			e.sync()
			e.reveal = true
			return true
		}
	}

	numCols := len(table.Children[rowIdx].Children)
	targetCol := colIdx
	if colIdx+spanCols >= numCols && numCols > 1 && strings.TrimSpace(table.Children[rowIdx].Children[0].Text()) != "" {
		targetCol = 0
	}
	tableID := table.ID
	e.Engine.ResizeTable(true, 1)
	e.sync()
	for _, b := range e.Doc.Blocks {
		if b.ID == tableID {
			return focusCellAt(b, len(b.Children)-1, targetCol)
		}
	}
	if updated, _, _, ok := e.Engine.CellAt(leaf.Block.ID); ok {
		return focusCellAt(updated, len(updated.Children)-1, targetCol)
	}
	return true
}

func tableRowHasIncomingSpan(table *document.Block, rowIdx int) bool {
	for r := 0; r < rowIdx && r < len(table.Children); r++ {
		for _, cell := range table.Children[r].Children {
			_, spanRows := document.Span(cell)
			if r+spanRows > rowIdx {
				return true
			}
		}
	}
	return false
}

func tableCellHasContent(cell *document.Block) bool {
	if cell == nil {
		return false
	}
	if strings.TrimSpace(cell.Text()) != "" {
		return true
	}
	return slices.ContainsFunc(cell.Runs, document.Run.IsImage)
}

func (e *Editor) atTableBottomLastLine(position int) (*document.Block, bool) {
	leaf := e.Engine.LeafAt(position)
	if leaf.Block == nil || leaf.Block.Kind != "cell" {
		return nil, false
	}
	table, rowIdx, _, ok := e.Engine.CellAt(leaf.Block.ID)
	if !ok || table == nil || len(table.Children) == 0 {
		return nil, false
	}
	_, spanRows := document.Span(leaf.Block)
	if rowIdx+spanRows < len(table.Children) {
		return nil, false
	}
	if idx := e.rowIndexAt(position); idx >= 0 {
		cur := e.ensureRow(idx)
		if cur.layout != nil {
			local := max(0, min(position-cur.leaf.Start, cur.leaf.End-cur.leaf.Start))
			if lineIdx, count := visualLineIndex(cur.layout, local); count > 1 && lineIdx < count-1 {
				return nil, false
			}
		}
	}
	return table, true
}

// exitTrailingTableDown appends and focuses an empty paragraph when pressing
// Down on the last visual line of a table's bottom row with no following block
// in the same container (top-level document or column).
func (e *Editor) exitTrailingTableDown(position int) bool {
	if e.ReadOnly || e.Anchor != e.Caret {
		return false
	}
	table, ok := e.atTableBottomLastLine(position)
	if !ok {
		return false
	}
	parent, idx := findParentBlocks(&e.Doc.Blocks, table.ID)
	if parent == nil || idx != len(*parent)-1 {
		return false
	}
	tableID := table.ID
	e.UnmarkText()
	e.clearBlocks()
	e.tableSel = tableSelection{}
	e.Engine.Edit(func() {
		if p, i := findParentBlocks(&e.Doc.Blocks, tableID); p != nil {
			next := document.NewBlock("paragraph", "")
			*p = slices.Insert(*p, i+1, next)
			e.Engine.FocusBlock(next.ID)
		}
	})
	e.sync()
	e.reveal, e.vertical = true, false
	return true
}

// focusBlockAfterTable is a fallback for Down at the bottom line of a table
// when a following sibling exists in the same container but spatial vertical
// movement did not advance into it (e.g. a folded or zero-height sibling).
func (e *Editor) focusBlockAfterTable(position int) bool {
	if e.Anchor != e.Caret {
		return false
	}
	table, ok := e.atTableBottomLastLine(position)
	if !ok {
		return false
	}
	parent, idx := findParentBlocks(&e.Doc.Blocks, table.ID)
	if parent == nil || idx+1 >= len(*parent) {
		return false
	}
	nextID := (*parent)[idx+1].ID
	e.Engine.Reveal(nextID)
	e.Engine.FocusBlock(nextID)
	e.sync()
	e.reveal, e.vertical = true, false
	return e.Caret != position
}

// paintTables draws the bars, pins, dashed seam previews, row/column drag slots,
// and live column-width resize feedback.
func (e *Editor) paintTables(p *ui.Painter, bounds ui.Rect) {
	e.paintTableOverlay(p, bounds, "")
}

// The pinned copy shares the original table's selection and handle painting.
func (e *Editor) paintTableOverlay(p *ui.Painter, bounds ui.Rect, only string) {
	pg := e.page
	for i := range e.visibleDecorations(24) {
		d := *e.indexedDecoration(i)
		if only != "" && d.id != only {
			continue
		}
		// Include the bars and insertion pins above and beside the table.
		if d.kind != "table" || d.rect.Y+d.rect.H+24 < e.Scroll.Y() || d.rect.Y-24 > e.Scroll.Y()+e.viewport || len(d.cols) < 2 || !e.barsShown(d) {
			continue
		}
		ownerDY := e.ownerVisualDY(d.id)
		offset := func(r ui.Rect) ui.Rect {
			r.X += bounds.X
			r.Y += bounds.Y + ownerDY
			return r
		}
		sel := e.tableSel
		selected := func(rows bool, i int) bool {
			return sel.ok && sel.id == d.id && sel.rows == rows && sel.intersects(i, 1)
		}
		// The selected line's cells, red while its delete is under the
		// pointer.
		if sel.ok && sel.id == d.id {
			fill := pg.CellSelected
			if e.tableDanger {
				fill = pg.DangerCell
			}
			p.Clip(offset(d.rect), tableCornerRadius(d.tableStyle), func() {
				for _, idx := range sel.indices() {
					var r ui.Rect
					if sel.rows && idx < len(d.rows)-1 {
						ry := e.tableRowVisualDY(d.id, idx)
						r = ui.Rect{X: d.rect.X, Y: d.rows[idx] + ry, W: d.rect.W, H: d.rows[idx+1] - d.rows[idx]}
					} else if !sel.rows && idx < len(d.cols)-1 {
						cx := e.tableColVisualDX(d.id, idx)
						r = ui.Rect{X: d.cols[idx] + cx, Y: d.rect.Y, W: d.cols[idx+1] - d.cols[idx], H: d.rect.H}
					}
					p.Fill(offset(r), fill, 0)
				}
			})
		}
		if id, r, ok := e.cellRange(); ok && id == d.id {
			cells := ui.Rect{X: d.cols[r.Col0], Y: d.rows[r.Row0], W: d.cols[r.Col1+1] - d.cols[r.Col0], H: d.rows[r.Row1+1] - d.rows[r.Row0]}
			p.Clip(offset(d.rect), tableCornerRadius(d.tableStyle), func() {
				if !e.tableCellSel.focusOnly {
					p.Fill(offset(cells), pg.CellSelected, 0)
				}
				if e.tableCellSel.ok && e.tableCellSel.id == d.id {
					p.Border(offset(cells), pg.Marker, 1.5, 0)
				}
			})
		}
		if e.ReadOnly {
			// Only the selection shows: the bars and pins below change the table.
			continue
		}
		for i := 0; i < len(d.cols)-1; i++ {
			cb := columnBar(d, i)
			cx := e.tableColVisualDX(d.id, i)
			if e.tableColDrag.active && e.tableColDrag.id == d.id && e.tableColDrag.from == i {
				cx += e.tableColDrag.x - e.tableColDrag.startX
			}
			vis := offset(cb)
			vis.X += cx
			e.paintBar(p, vis, cb, selected(false, i) || e.tableColDrag.active && e.tableColDrag.id == d.id && e.tableColDrag.from == i, e.tableHint.matches(d.id, false, i))
		}
		for i := 0; i < len(d.rows)-1; i++ {
			rb := rowBar(d, i)
			ry := e.tableRowVisualDY(d.id, i)
			if e.tableDrag.active && e.tableDrag.id == d.id && e.tableDrag.from == i {
				ry += e.tableDrag.y - e.tableDrag.startY
			}
			vis := offset(rb)
			vis.Y += ry
			e.paintBar(p, vis, rb, selected(true, i) || e.tableDrag.active && e.tableDrag.id == d.id && e.tableDrag.from == i, e.tableHint.matches(d.id, true, i))
		}
		if e.tableColDrag.active && e.tableColDrag.id == d.id && e.tableColDrag.from < len(d.cols)-1 {
			dragW := d.cols[e.tableColDrag.from+1] - d.cols[e.tableColDrag.from]
			slot := offset(ui.Rect{X: e.tableColDragLandingX(d), Y: d.rect.Y, W: dragW, H: d.rect.H})
			p.Fill(slot, pg.Marker.Alpha(0.08), 4)
			p.StrokeDashed(slot, pg.Marker.Alpha(0.65), 4, 1.25)

			liftedX := d.cols[e.tableColDrag.from] + (e.tableColDrag.x - e.tableColDrag.startX)
			lifted := offset(ui.Rect{X: liftedX, Y: d.rect.Y, W: dragW, H: d.rect.H})
			p.Shadow(lifted, 6, 0, 4, 14, 0, pg.MathShadow)
			p.Fill(lifted, pg.Popover.Alpha(0.88), 6)
			p.Border(lifted, pg.Marker.Alpha(0.75), 1.5, 6)
		}
		if e.tableDrag.active && e.tableDrag.id == d.id && e.tableDrag.from < len(d.rows)-1 {
			dragH := d.rows[e.tableDrag.from+1] - d.rows[e.tableDrag.from]
			slot := offset(ui.Rect{X: d.rect.X, Y: e.tableDragLandingY(d), W: d.rect.W, H: dragH})
			p.Fill(slot, pg.Marker.Alpha(0.08), 4)
			p.StrokeDashed(slot, pg.Marker.Alpha(0.65), 4, 1.25)

			liftedY := d.rows[e.tableDrag.from] + (e.tableDrag.y - e.tableDrag.startY)
			lifted := offset(ui.Rect{X: d.rect.X, Y: liftedY, W: d.rect.W, H: dragH})
			p.Shadow(lifted, 6, 0, 4, 14, 0, pg.MathShadow)
			p.Fill(lifted, pg.Popover.Alpha(0.88), 6)
			p.Border(lifted, pg.Marker.Alpha(0.75), 1.5, 6)
		}
		if e.resizing != nil && e.resizing.id == d.id {
			e.paintColumnResizePreview(p, bounds, d, ownerDY)
		}
		if cols, k, ok := e.hoveredPin(d); ok && only == "" {
			r := offset(pin(d, cols, k))
			if cols {
				slot := ui.Rect{X: r.X + 4, Y: bounds.Y + d.rect.Y + ownerDY, W: 8, H: d.rect.H}
				p.Fill(slot, pg.Marker.Alpha(0.10), 3)
				p.StrokeDashed(slot, pg.Marker.Alpha(0.75), 3, 1)
			} else {
				slot := ui.Rect{X: bounds.X + d.rect.X, Y: r.Y + 4, W: d.rect.W, H: 8}
				p.Fill(slot, pg.Marker.Alpha(0.10), 3)
				p.StrokeDashed(slot, pg.Marker.Alpha(0.75), 3, 1)
			}
			p.Fill(r, pg.Marker, 8)
			p.Icon(iconPlus, ui.Rect{X: r.X + 3, Y: r.Y + 3, W: 10, H: 10}, pg.OnMarker)
		}
	}
}

func (e *Editor) paintColumnResizePreview(p *ui.Painter, bounds ui.Rect, d decoration, ownerDY float32) {
	r := e.resizing
	if r == nil {
		return
	}
	if r.isRowHeight {
		newH, delta := computeTableRowResize(r, e.resizeY)
		lineY := bounds.Y + r.y + delta + ownerDY
		lineColor := e.page.Marker
		p.Fill(ui.Rect{X: bounds.X + d.rect.X, Y: lineY - 1, W: d.rect.W, H: 2}, lineColor, 1)

		label := fmt.Sprintf("%dpx", int(math.Round(float64(newH))))
		span := ui.Span{Text: label, Style: style.Of(style.FontSize(11.5), style.FontWeight(600), style.TextColor(e.page.OnScrim), style.FontFeatures("tnum"))}
		tw, th := measureSpan(p, span)
		pw, ph := tw+14, float32(22)
		pill := ui.Rect{
			X: bounds.X + d.rect.X + (d.rect.W-pw)/2,
			Y: lineY + 6,
			W: pw,
			H: ph,
		}
		p.Fill(pill, e.page.Scrim, 6)
		p.RichText(pill.X+7, pill.Y+(ph-th)/2, 0, span)
		return
	}
	if r.col < 0 || r.col >= len(r.widths) {
		return
	}
	widths, totalW, delta, squeezed, snapped := computeTableColResize(r, e.resizeX, e.resizeMoved)
	lineX := bounds.X + r.x + delta
	topY := bounds.Y + d.rect.Y + ownerDY
	lineColor := e.page.Marker
	if snapped {
		lineColor = p.Theme().Accent
	}
	p.Fill(ui.Rect{X: lineX - 1, Y: topY, W: 2, H: d.rect.H}, lineColor, 1)

	px0 := int(math.Round(float64(widths[r.col])))
	pxTotal := int(math.Round(float64(totalW)))
	var label string
	switch {
	case r.col == len(widths)-1:
		label = fmt.Sprintf("%dpx · %s %dpx", px0, i18n.T("总宽"), pxTotal)
	case squeezed && r.col+1 < len(widths):
		px1 := int(math.Round(float64(widths[r.col+1])))
		label = fmt.Sprintf("%dpx · %dpx", px0, px1)
	default:
		label = fmt.Sprintf("%dpx · %s %dpx", px0, i18n.T("总宽"), pxTotal)
	}
	span := ui.Span{Text: label, Style: style.Of(style.FontSize(11.5), style.FontWeight(600), style.TextColor(e.page.OnScrim), style.FontFeatures("tnum"))}
	tw, th := measureSpan(p, span)
	pw, ph := tw+14, float32(22)
	pill := ui.Rect{
		X: max(bounds.X+d.rect.X, min(lineX-pw/2, bounds.X+d.rect.X+max(d.rect.W, totalW)-pw)),
		Y: topY - tableBarGap - tableBar - ph - 4,
		W: pw,
		H: ph,
	}
	p.Fill(pill, e.page.Scrim, 6)
	if snapped {
		p.Border(pill, lineColor.Alpha(0.85), 1, 6)
	}
	p.RichText(pill.X+7, pill.Y+(ph-th)/2, 0, span)
}

// paintBar draws one bar segment at r (local is its page rectangle).
func (e *Editor) paintBar(p *ui.Painter, r, local ui.Rect, selected, hint bool) {
	pg := e.page
	fill := pg.BarFill
	switch {
	case selected && e.tableDanger:
		fill = pg.Danger
	case selected:
		fill = pg.BarSelected
	case e.hovered(local, 0):
		fill = pg.BarHover
	}
	if r.W > r.H {
		r.X, r.W = r.X+1, r.W-2
	} else {
		r.Y, r.H = r.Y+1, r.H-2
	}
	p.Fill(r, fill, 3)
	// A short inset stroke marks the last deletion. The full bar fill
	// remains reserved for an actual selection.
	if hint && !selected {
		w, h := min(18, r.W-4), float32(3)
		if r.H > r.W {
			w, h = 3, min(18, r.H-4)
		}
		if w > 0 && h > 0 {
			p.Fill(ui.Rect{X: r.X + (r.W-w)/2, Y: r.Y + (r.H-h)/2, W: w, H: h}, pg.Marker, 1.5)
		}
	}
}

// tableControl runs a press on table d's pins or bars.
func (e *Editor) tableControl(d decoration, x, y float32, mods ui.Modifiers) bool {
	if len(d.cols) < 2 || !e.barsShown(d) {
		return false
	}
	if e.behindTableHeader(d, y) {
		top, _ := e.stickyTableTop(d)
		if y >= top {
			return x >= d.rect.X-tableStickyInset && x < d.rect.X
		}
		y -= top - d.rect.Y
	}
	in := func(r ui.Rect) bool { return x >= r.X && x <= r.X+r.W && y >= r.Y && y <= r.Y+r.H }
	insert := func(cols bool, k int) {
		e.tableSel = tableSelection{}
		e.Engine.TableInsert(d.id, !cols, k)
		e.sync()
		e.RequestFocus, e.reveal = true, true
	}
	for k := range d.cols {
		if in(pin(d, true, k)) {
			insert(true, k)
			return true
		}
	}
	for k := range d.rows {
		if in(pin(d, false, k)) {
			insert(false, k)
			return true
		}
	}
	for i := 0; i < len(d.cols)-1; i++ {
		if in(columnBar(d, i)) {
			e.pressTableLine(d.id, false, i, mods)
			if mods&(ui.Cmd|ui.Shift) == 0 && len(d.cols)-1 >= 2 {
				e.tableColDrag = tableColDrag{id: d.id, from: i, to: i, startX: x, x: x, holding: true}
			}
			return true
		}
	}
	for i := 0; i < len(d.rows)-1; i++ {
		if in(rowBar(d, i)) {
			e.pressTableLine(d.id, true, i, mods)
			if mods&(ui.Cmd|ui.Shift) == 0 && len(d.rows)-1 >= 2 {
				e.tableDrag = tableRowDrag{id: d.id, from: i, to: i, startY: y, y: y, holding: true}
			}
			return true
		}
	}
	return false
}

func (sel tableSelection) formatTarget(r document.CellRange) document.CellSelection {
	if sel.multi != nil {
		return document.TableLines{Rows: sel.rows, Indices: sel.multi.indices}
	}
	return r
}

func (e *Editor) pressTableLine(id string, rows bool, index int, mods ui.Modifiers) {
	sel := e.tableSel
	if !sel.ok || sel.id != id || sel.rows != rows || mods&(ui.Cmd|ui.Shift) == 0 {
		e.SelectTableLine(id, rows, index)
		return
	}
	anchor := index
	var lines []int
	if mods&ui.Shift != 0 {
		anchor = sel.index
		if sel.multi != nil {
			anchor = sel.multi.anchor
		}
		lo, hi := min(anchor, index), max(anchor, index)
		lines = make([]int, hi-lo+1)
		for i := range lines {
			lines[i] = lo + i
		}
	} else {
		lines = slices.Clone(sel.indices())
		at, found := slices.BinarySearch(lines, index)
		if found {
			lines = slices.Delete(lines, at, at+1)
			if len(lines) == 0 {
				e.enterSelectedLine(false)
				return
			}
			index = lines[min(at, len(lines)-1)]
			anchor = index
		} else {
			lines = slices.Insert(lines, at, index)
		}
	}
	sel.index = index
	sel.multi = nil
	if len(lines) > 1 {
		sel.multi = &tableLineSet{anchor: anchor, indices: lines}
	}
	e.tableSel = sel
}

// A resize or drag can end without a document edit to place the caret.
// Leave it in the active line without scrolling under the pointer.
func (e *Editor) leaveLineForTableGesture() {
	if e.tableSel.ok {
		e.enterSelectedLine(false)
		e.reveal = false
	}
}

// enterSelectedLine consumes the first navigation key. The previous
// caret is retained for structural edits only and may be outside the table.
func (e *Editor) enterSelectedLine(backward bool) {
	d, ok := e.selectedLine()
	sel := e.tableSel
	e.tableSel = tableSelection{}
	if !ok || len(d.rows) < 2 || len(d.cols) < 2 {
		e.blur()
		return
	}
	row, col := e.tableLineEntry(d, sel, backward)
	cell := tableCellAnchorBlock(e.Engine.BlockByID(sel.id), row, col)
	if cell == nil {
		e.blur()
		return
	}
	leaf, ok := e.Engine.LeafByID(cell.ID)
	if !ok {
		e.blur()
		return
	}
	at := leaf.Start
	if backward {
		at = leaf.End
	}
	e.SetSelection(at, at)
	e.vertical = false
	e.reveal = true
}

// tableLineEntry chooses an edge of the active line. For columns prefer
// fully visible body rows so keyboard navigation stays in the viewport.
func (e *Editor) tableLineEntry(d decoration, line tableSelection, backward bool) (int, int) {
	row, col := line.index, 0
	if line.rows {
		if backward {
			col = len(d.cols) - 2
		}
	} else {
		col = line.index
		start, end := e.tableBodyTop(d), e.Scroll.Y()+e.viewport
		if d.hasHeaderRow && len(d.rows) > 2 {
			start = max(start, d.rows[1])
		}
		first, atEdge := slices.BinarySearch(d.rows, start)
		last, exact := slices.BinarySearch(d.rows, end)
		if !exact {
			last--
		}
		// Row edges are exclusive at the bottom. If the only visible
		// cell is taller than the window, use the intersecting row.
		row = first
		if first >= last {
			if !atEdge {
				row = max(0, first-1)
			}
		} else if backward {
			row = last - 1
		}
		row = min(row, len(d.rows)-2)
	}
	return row, col
}

// SelectTableLine selects row (rows) or column index of table id, as a
// press on its bar does.
func (e *Editor) SelectTableLine(id string, rows bool, index int) {
	withoutCaret := e.tableHint.ok && !e.tableCellSel.focusOnly || e.tableSel.withoutCaret
	// Keep the caret for structural edits, but retire the previous selection.
	e.UnmarkText()
	e.clearBlocks()
	e.SetSelection(e.Caret, e.Caret)
	e.clearTableCellSel()
	e.tableSel = tableSelection{id: id, rows: rows, index: index, ok: true, withoutCaret: withoutCaret}
	e.tableHint = tableSelection{}
}

// clearTableCellSel dismisses any explicit single-cell selection.
func (e *Editor) clearTableCellSel() {
	e.tableCellSel = tableCellSelection{}
}

// SelectTableCell selects a single table cell (ordinary or merged) so the user
// can inspect and apply cell-level formatting even on empty cells.
func (e *Editor) SelectTableCell(tableID, cellID string) bool {
	return e.selectTableCell(tableID, cellID, false)
}

func (e *Editor) selectTableCell(tableID, cellID string, focusOnly bool) bool {
	if e.ReadOnly || cellID == "" {
		return false
	}
	table, _, _, ok := e.Engine.CellAt(cellID)
	if !ok || table == nil || (tableID != "" && table.ID != tableID) {
		return false
	}
	leaf, ok := e.Engine.LeafByID(cellID)
	if !ok {
		return false
	}
	e.UnmarkText()
	e.clearBlocks()
	e.tableSel = tableSelection{}
	e.cellFillOpen, e.cellAlignOpen, e.cellVAlignOpen, e.tableStyleOpen = false, false, false, false
	e.SetSelection(leaf.End, leaf.End)
	e.tableHint = tableSelection{}
	e.tableCellSel = tableCellSelection{id: table.ID, cellID: cellID, ok: true, focusOnly: focusOnly}
	e.reveal = true
	return true
}

// selectedTableCell resolves the active single-cell selection, clearing it if
// the cell no longer exists.
func (e *Editor) selectedTableCell() (string, document.CellRange, *document.Block, bool) {
	if !e.tableCellSel.ok {
		return "", document.CellRange{}, nil, false
	}
	table, row, col, ok := e.Engine.CellAt(e.tableCellSel.cellID)
	if !ok || table == nil || table.ID != e.tableCellSel.id {
		e.tableCellSel = tableCellSelection{}
		return "", document.CellRange{}, nil, false
	}
	cr := document.Expand(table, document.CellRange{Row0: row, Col0: col, Row1: row, Col1: col})
	return table.ID, cr, table.Children[row].Children[col], true
}

// tableCellEdgeAt reports whether (x, y) lies in a table cell's inner left
// selection margin, clear of the column border resizer and row height border.
func (e *Editor) tableCellEdgeAt(x, y float32) (tableID, cellID string, ok bool) {
	y = e.headerPoint(x, y)
	if e.ReadOnly || e.dragging || e.dragID != "" || e.resizing != nil || e.tableDrag.holding || e.tableColDrag.holding {
		return "", "", false
	}
	for i := range e.decorationSpace.between(y-2, y+2) {
		d := *e.indexedDecoration(i)
		if d.kind != "cell" || d.rect.W < 20 || d.rect.H < 12 {
			continue
		}
		if x >= d.rect.X+5 && x <= d.rect.X+12 && y >= d.rect.Y+4 && y <= d.rect.Y+d.rect.H-4 {
			return d.ownerID, d.id, true
		}
	}
	return "", "", false
}

// moveSelectedTableCell moves an active single-cell selection by (dr, dc)
// across visible cells, stepping over merged spans.
func (e *Editor) moveSelectedTableCell(dr, dc int) bool {
	if !e.tableCellSel.ok {
		return false
	}
	table, row, col, ok := e.Engine.CellAt(e.tableCellSel.cellID)
	if !ok || table == nil || len(table.Children) == 0 {
		e.clearTableCellSel()
		return false
	}
	nrows := len(table.Children)
	ncols := len(table.Children[0].Children)
	spanCols, spanRows := document.Span(table.Children[row].Children[col])
	nr, nc := row, col
	switch {
	case dr > 0:
		nr = row + spanRows
	case dr < 0:
		nr = row - 1
	case dc > 0:
		nc = col + spanCols
	case dc < 0:
		nc = col - 1
	}
	if nr < 0 || nr >= nrows || nc < 0 || nc >= ncols {
		return true
	}
	target := tableCellAnchorBlock(table, nr, nc)
	if target == nil {
		return true
	}
	return e.selectTableCell(table.ID, target.ID, e.tableCellSel.focusOnly)
}

// stepSelectedTableCell moves an active single-cell selection to the next or
// previous visible cell in reading order (Tab / Shift+Tab).
func (e *Editor) stepSelectedTableCell(delta int) bool {
	if !e.tableCellSel.ok {
		return false
	}
	table, _, _, ok := e.Engine.CellAt(e.tableCellSel.cellID)
	if !ok || table == nil {
		e.clearTableCellSel()
		return false
	}
	covered := document.CoveredCells(table)
	var cells []*document.Block
	curIdx := -1
	for _, tr := range table.Children {
		for _, cell := range tr.Children {
			if covered[cell] {
				continue
			}
			if cell.ID == e.tableCellSel.cellID {
				curIdx = len(cells)
			}
			cells = append(cells, cell)
		}
	}
	if curIdx < 0 || len(cells) == 0 {
		return false
	}
	next := curIdx + delta
	if next < 0 || next >= len(cells) {
		return true
	}
	return e.selectTableCell(table.ID, cells[next].ID, e.tableCellSel.focusOnly)
}

func tableCellAnchorBlock(table *document.Block, row, col int) *document.Block {
	if table == nil || row < 0 || row >= len(table.Children) || col < 0 || col >= len(table.Children[row].Children) {
		return nil
	}
	for r := 0; r <= row; r++ {
		tr := table.Children[r]
		for c := 0; c <= col && c < len(tr.Children); c++ {
			cell := tr.Children[c]
			sc, sr := document.Span(cell)
			if r <= row && row < r+sr && c <= col && col < c+sc {
				return cell
			}
		}
	}
	return table.Children[row].Children[col]
}

// clearSelectedTableCellText clears the text inside the explicitly selected
// single cell while keeping the cell selected.
func (e *Editor) clearSelectedTableCellText() bool {
	tableID, _, cell, ok := e.selectedTableCell()
	if !ok || cell == nil {
		return false
	}
	leaf, ok := e.Engine.LeafByID(cell.ID)
	if !ok {
		return false
	}
	if leaf.Start < leaf.End {
		e.Engine.Replace(leaf.Start, leaf.End, "")
		e.sync()
	}
	e.SelectTableCell(tableID, cell.ID)
	return true
}

// enterTableHint turns a passive marker into keyboard focus only on
// explicit navigation. Prefer whole body rows clear of the pinned header.
func (e *Editor) enterTableHint(backward bool) bool {
	hint := e.tableHint
	d, ok := e.tableDecoration(hint.id)
	table := e.Engine.BlockByID(hint.id)
	if !ok || table == nil || len(d.rows) < 2 || len(d.cols) < 2 {
		return false
	}
	row, col := e.tableLineEntry(d, hint, backward)
	target := tableCellAnchorBlock(table, row, col)
	if target == nil || !e.selectTableCell(hint.id, target.ID, true) {
		return false
	}
	if d.rows[row] >= e.Scroll.Y() && d.rows[row+1] <= e.Scroll.Y()+e.viewport {
		e.reveal = false
	}
	return true
}

// A pinned header is visible, but the body text scrolled behind it is not.
func (e *Editor) visibleTableCaret(id string) bool {
	leaf := e.Engine.LeafAt(e.Caret)
	if leaf.Owner != id || leaf.Block.Kind != "cell" || e.viewport <= 0 {
		return false
	}
	d, ok := e.tableDecoration(id)
	if !ok {
		return false
	}
	top := e.Scroll.Y()

	if _, row, _, ok := e.Engine.CellAt(leaf.Block.ID); ok && row > 0 {
		top = e.tableBodyTop(d)
	}
	r, _, ok := e.BoundsForRange(ui.TextInputRange{Start: e.Caret, End: e.Caret})
	return ok && r.Y+r.H > top && r.Y < e.Scroll.Y()+e.viewport
}

// A marker has no editing target until the retained cell scrolls back into view.
func (e *Editor) passiveTableHint() bool {
	return e.tableHint.ok && (!e.tableCellSel.focusOnly || !e.visibleTableCaret(e.tableHint.id))
}

func (e *Editor) tableDeleteOrigin(id string) (string, bool) {
	leaf := e.Engine.LeafAt(e.Caret)
	if e.tableSel.withoutCaret || (e.tableHint.ok && !e.tableCellSel.focusOnly) || leaf.Owner != id || leaf.Block.Kind != "cell" {
		return "", false
	}
	return leaf.Block.ID, e.visibleTableCaret(id)
}

func (e *Editor) deleteTableLine() {
	sel := e.tableSel
	original, visible := e.tableDeleteOrigin(sel.id)
	e.Engine.TableDeleteLines(sel.id, sel.rows, sel.indices())
	e.tableSel, e.tableDanger = tableSelection{}, false
	e.sync()
	e.RequestFocus = true
	e.focusAfterTableDelete(sel, original, visible)
}

// Mark the deletion independently of the editing position. Only transfer
// focus to a replacement cell if the deleted cell was visible.
func (e *Editor) focusAfterTableDelete(sel tableSelection, original string, visible bool) {
	e.tableHint = tableSelection{}
	e.clearTableCellSel()
	table := e.Engine.BlockByID(sel.id)
	if table == nil || len(table.Children) == 0 {
		e.reveal = true // The entire table was removed.
		return
	}
	e.reveal = false
	leaf := e.Engine.LeafAt(e.Caret)
	if visible || leaf.Block.ID == original {
		e.tableCellSel = tableCellSelection{id: sel.id, cellID: leaf.Block.ID, ok: true, focusOnly: true}
	}
	count := len(table.Children)
	if !sel.rows {
		count = len(table.Children[0].Children)
	}
	// Consecutive deletions leave one gap. Separate gaps each get a marker.
	gaps := slices.Clone(sel.indices())
	for i, idx := range gaps {
		gaps[i] = min(idx-i, count-1)
	}
	gaps = slices.Compact(gaps)
	e.tableHint = tableSelection{id: sel.id, rows: sel.rows, index: gaps[0], ok: true}
	if len(gaps) > 1 {
		e.tableHint.multi = &tableLineSet{indices: gaps}
	}
}

// Recover the deleted lines from the surviving row or column IDs on
// redo. A merged cell's anchor can be on a different line.
func (e *Editor) restoreTableDeleteFocus(before *document.Document, old *document.Block, original string, visible bool) {
	e.tableHint = tableSelection{}
	if e.tableCellSel.focusOnly {
		e.clearTableCellSel()
	}
	// The caret captured for redo can be in another paragraph if the
	// user clicked away before undo. Prefer the transaction's table.
	leaf := e.Engine.LeafAt(e.Caret)
	if old == nil {
		if leaf.Block.Kind != "cell" || e.Anchor != e.Caret {
			return
		}
		old, _, _, _ = before.CellAt(leaf.Block.ID)
		if old == nil || old.ID != leaf.Owner {
			return
		}
	}
	if leaf.Owner != old.ID || e.Anchor != e.Caret {
		original, visible = "", false
	}
	table := e.Engine.BlockByID(old.ID)
	if table == nil || len(table.Children) == 0 {
		return
	}
	prev, next := old.Children, table.Children
	rows := len(prev) > len(next)
	if !rows {
		prev, next = prev[0].Children, next[0].Children
	}
	if len(prev) <= len(next) {
		return
	}
	var removed []int
	j := 0
	for i, line := range prev {
		if j < len(next) && line.ID == next[j].ID {
			j++
			continue
		}
		removed = append(removed, i)
	}
	if j != len(next) {
		return
	}
	sel := tableSelection{id: table.ID, rows: rows, index: removed[0], ok: true}
	if len(removed) > 1 {
		sel.multi = &tableLineSet{indices: removed}
	}
	e.focusAfterTableDelete(sel, original, visible)
}

// A focus border is drawn like a selection but formats only future input.
func (e *Editor) formattingCellRange() (string, document.CellRange, bool) {
	if e.tableCellSel.focusOnly {
		return "", document.CellRange{}, false
	}
	return e.cellRange()
}

// cellRange is the rectangle of cells currently selected: either an explicit
// single-cell selection or a text selection running across two or more cells
// of one table, grown over merged cells.
func (e *Editor) cellRange() (string, document.CellRange, bool) {
	sel := e.Selection().Range
	if e.tableSel.multi == nil && sel.Start != sel.End {
		a, z := e.Engine.LeafAt(sel.Start), e.Engine.LeafAt(sel.End)
		if a.Block != z.Block && a.Block.Kind == "cell" && z.Block.Kind == "cell" && a.Owner == z.Owner {
			table, r0, c0, ok0 := e.Engine.CellAt(a.Block.ID)
			_, r1, c1, ok1 := e.Engine.CellAt(z.Block.ID)
			if ok0 && ok1 {
				r := document.CellRange{Row0: min(r0, r1), Col0: min(c0, c1), Row1: max(r0, r1), Col1: max(c0, c1)}
				return table.ID, document.Expand(table, r), true
			}
		}
	}
	if id, r, _, ok := e.selectedTableCell(); ok {
		return id, r, true
	}
	return "", document.CellRange{}, false
}

// caretCell is the merged cell holding the caret, if any.
func (e *Editor) caretCell() (*document.Block, bool) {
	leaf := e.Engine.LeafAt(e.Caret)
	if leaf.Block.Kind != "cell" {
		return nil, false
	}
	cols, rows := document.Span(leaf.Block)
	return leaf.Block, cols > 1 || rows > 1
}

// cellFillButton opens the cell background panel.
func (e *Editor) cellFillButton() {
	b := ui.ButtonBase().Key("table:fill").Style(style.Width(24), style.Height(24)).Style(style.Radius(4), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).Label(i18n.T("单元格背景颜色")).Tooltip(i18n.T("单元格背景颜色")).KeepFocus()
	b.Style(style.Hover(style.Background(e.page.Hover)))
	if e.cellFillOpen {
		b.Style(style.Background(e.page.Hover))
	}
	b.Children(func() {
		ui.Icon(iconPaintBucket).Style(style.FontSize(18), style.TextColor(e.page.CodeText))
	})
	b.OnClick(func() {
		e.cellFillOpen, e.cellFillOpened = !e.cellFillOpen, true
		e.invalidate()
	})
}

// cellFillPanel picks the background of the cells of r in table id.
func (e *Editor) cellFillPanel(posX, posY func() float32, id string, r document.CellSelection, current string) {
	if !e.cellFillOpen {
		return
	}

	pg := e.page
	panel := ui.Column().Key("cell-fill-panel").Style(style.Position(style.Absolute), style.Left(posX), style.Top(posY), style.Width(230), style.Padding(4, 10, 12, 10))
	e.popover(panel).Children(func() {
		ui.Text(i18n.T("单元格背景颜色")).Style(style.FontSize(12), style.TextColor(style.Palette.Text), style.Margin(7, 0, 4, 0))
		names := append([]string{""}, document.TextHighlights...)
		ui.Column().Style(style.Gap(4)).Children(func() {
			for row := 0; row < len(names); row += 8 {
				ui.Row().Key(row).Style(style.Justify(style.SpaceBetween)).Children(func() {
					for _, name := range names[row:min(row+8, len(names))] {
						label := i18n.T("无背景颜色")
						if name != "" {
							label = i18n.T("单元格背景：") + ColorName(name, true)
						}
						s := ui.ButtonBase().Key("cf:"+name).Style(style.Width(26), style.Height(26)).Style(style.Radius(4), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).Label(label).Tooltip(label).KeepFocus()
						if current == name {
							s.Style(style.BorderWidth(2), style.BorderColor(pg.CodeHover))
						} else {
							s.Style(style.Hover(style.Background(pg.Hover)))
						}
						s.Children(func() {
							box := ui.Box().Style(style.Width(22), style.Height(22)).Style(style.Radius(2), style.BorderWidth(1), style.BorderColor(pg.Hover))
							if name == "" {
								box.Style(style.Background(style.Palette.Background)).Style(style.Align(style.Center), style.Justify(style.Center)).Children(func() {
									ui.Icon(iconSlash).Style(style.FontSize(20), style.TextColor(pg.Placeholder))
								})
							} else {
								box.Style(style.Background(pg.CellFills[name]))
							}
						})
						s.OnClick(func() {
							e.Engine.SetCellBackground(id, r, name)
							e.cellFillOpen = false
							e.Focus()
						})
					}
				})
			}
		})
	})
	panel.OnPressOutside(func() { e.cellFillOpen = false; e.invalidate() })
	e.cellFillOpened = false
}

type tableToolbarMode uint8

const (
	tableToolbarNone tableToolbarMode = iota
	tableToolbarCells
	tableToolbarLine
	tableToolbarMergedCaret
)

type tableToolbarKey struct {
	multi           *tableLineSet
	allLines        bool
	mode            tableToolbarMode
	tableID         string
	cellID          string
	r               document.CellRange
	rows            bool
	index           int
	canSort         bool
	hasHeader       bool
	hasHeaderCol    bool
	tableStyle      string
	hasCustomWidths bool
	hasCustomRowH   bool
	merged          bool
	single          bool
	style           document.Style
	align, valign   string
	bg              string
	fillOpen        bool
}

func (e *Editor) tableMenuOpen() bool {
	return e.cellFillOpen || e.cellAlignOpen || e.cellVAlignOpen || e.tableStyleOpen
}

func (e *Editor) hasCompetingPopup() bool {
	return e.slashOpen || e.ctxMenuOpen || e.menuOpen || e.linkOpen ||
		e.colorOpen || e.langOpen || e.listNumOpen || e.wiki.open ||
		e.complete.open || e.calc.open || e.dbPickerOpen ||
		e.markPop.open || e.annotatePanel || e.inlineEditing != ""
}

func (e *Editor) cellAlignPair(table *document.Block, r document.CellRange) (align, valign, bg string) {
	if table == nil || r.Row0 < 0 || r.Row0 >= len(table.Children) || r.Col0 < 0 || r.Col0 >= len(table.Children[r.Row0].Children) {
		return "", "", ""
	}
	cell := table.Children[r.Row0].Children[r.Col0]
	return cell.Align, normCellVAlign(cell.VAlign), cell.Background
}

func (e *Editor) tableToolbarState() tableToolbarKey {
	if e.ReadOnly || e.colors != nil || e.tableCellSel.focusOnly || e.tableHint.ok {
		return tableToolbarKey{}
	}
	activeFocus := e.focused || e.tableMenuOpen()
	if id, r, ok := e.cellRange(); ok && activeFocus && !e.dragging && !e.ctxMenuOpen {
		d, ok := e.tableDecoration(id)
		if !ok || len(d.cols) <= r.Col1+1 || len(d.rows) <= r.Row1+1 {
			return tableToolbarKey{}
		}
		table := e.blockByID(id)
		if table == nil || table.Kind != "table" {
			return tableToolbarKey{}
		}
		merged := false
		for ri := r.Row0; ri <= r.Row1 && ri < len(table.Children); ri++ {
			for ci := r.Col0; ci <= r.Col1 && ci < len(table.Children[ri].Children); ci++ {
				if cols, rows := document.Span(table.Children[ri].Children[ci]); cols > 1 || rows > 1 {
					merged = true
				}
			}
		}
		single := func() bool {
			cols, rows := document.Span(table.Children[r.Row0].Children[r.Col0])
			return r.Row1-r.Row0+1 == rows && r.Col1-r.Col0+1 == cols
		}()
		align, valign, bg := e.cellAlignPair(table, r)
		return tableToolbarKey{
			mode:     tableToolbarCells,
			tableID:  id,
			r:        r,
			merged:   merged,
			single:   single,
			style:    e.Engine.CellsStyle(id, r),
			align:    align,
			valign:   valign,
			bg:       bg,
			fillOpen: e.cellFillOpen,
		}
	}
	if d, ok := e.selectedLine(); ok {
		sel := e.tableSel
		lines := document.CellRange{Row0: 0, Col0: sel.index, Row1: len(d.rows) - 2, Col1: sel.index}
		if sel.rows {
			lines = document.CellRange{Row0: sel.index, Col0: 0, Row1: sel.index, Col1: len(d.cols) - 2}
		}
		table := e.blockByID(sel.id)
		if sel.multi != nil {
			n := len(d.cols) - 1
			if sel.rows {
				n = len(d.rows) - 1
			}
			target := sel.formatTarget(lines)
			st := tableToolbarKey{mode: tableToolbarLine, tableID: sel.id, rows: sel.rows, index: sel.index, r: lines, multi: sel.multi, allLines: len(sel.multi.indices) == n, style: e.Engine.CellsStyle(sel.id, target), fillOpen: e.cellFillOpen}
			// Mixed selections must not show a checkmark for the first cell alone.
			first := true
			for cell := range target.Cells(table) {
				a, v := normCellAlign(cell.Align), normCellVAlign(cell.VAlign)
				if first {
					st.align, st.valign, st.bg = a, v, cell.Background
					first = false
					continue
				}
				if st.align != a {
					st.align = "mixed"
				}
				if st.valign != v {
					st.valign = "mixed"
				}
				if st.bg != cell.Background {
					st.bg = "mixed"
				}
			}
			return st
		}
		align, valign, bg := e.cellAlignPair(table, lines)
		return tableToolbarKey{
			mode:            tableToolbarLine,
			tableID:         sel.id,
			r:               lines,
			rows:            sel.rows,
			index:           sel.index,
			canSort:         !sel.rows && e.Doc.CanSortTable(sel.id),
			hasHeader:       document.TableHasHeader(table),
			hasHeaderCol:    document.TableHasHeaderCol(table),
			tableStyle:      document.NormalizeTableStyle(table.TableStyle),
			hasCustomWidths: document.TableHasCustomSize(table),
			hasCustomRowH:   tableHasCustomRowHeight(table),
			style:           e.Engine.CellsStyle(sel.id, lines),
			align:           align,
			valign:          valign,
			bg:              bg,
			fillOpen:        e.cellFillOpen,
		}
	}
	if cell, ok := e.caretCell(); ok && activeFocus && !e.dragging && e.Anchor == e.Caret && !e.hasCompetingPopup() {
		table, row, col, ok := e.Engine.CellAt(cell.ID)
		if !ok || table == nil {
			return tableToolbarKey{}
		}
		d, ok := e.tableDecoration(table.ID)
		if !ok || col >= len(d.cols)-1 || row >= len(d.rows)-1 {
			return tableToolbarKey{}
		}
		cr := document.CellRange{Row0: row, Col0: col, Row1: row, Col1: col}
		align, valign, bg := e.cellAlignPair(table, cr)
		return tableToolbarKey{
			mode:     tableToolbarMergedCaret,
			tableID:  table.ID,
			cellID:   cell.ID,
			r:        cr,
			align:    align,
			valign:   valign,
			bg:       bg,
			fillOpen: e.cellFillOpen,
		}
	}
	return tableToolbarKey{}
}

func (e *Editor) clampTableToolbarRect(surface ui.Element, rawX, aboveY, belowY, barW float32) (x, y float32) {
	c := ui.Current()
	bounds := e.surfaceBounds(surface)
	windowW, windowH := c.Size().Peek().Width, c.Size().Peek().Height
	x = bounds.X + rawX
	if windowW > 0 {
		x = max(8, min(x, max(8, windowW-barW-12)))
	} else {
		x = max(8, x)
	}
	sy := min(max(0, e.Scroll.Y()), e.outlineState.scrollMax)
	top := bounds.Y + sy
	bottom := top + e.viewport
	if e.viewport <= 0 && windowH > 0 {
		bottom = windowH
	}
	y = bounds.Y + aboveY
	if y < top+4 {
		y = bounds.Y + belowY
		if bottom > top && y+40 > bottom-4 {
			y = top + 8
		}
	}
	return x, y
}

func (e *Editor) tableFillPanelPos(barPos func() (float32, float32)) (posX, posY func() float32) {
	c := ui.Current()
	posX = func() float32 {
		bx, _ := barPos()
		windowW := c.Size().Peek().Width
		if windowW > 0 {
			return max(8, min(bx, max(8, windowW-230-12)))
		}
		return max(8, bx)
	}
	posY = func() float32 {
		_, by := barPos()
		windowH := c.Size().Peek().Height
		if windowH > 0 && by+44+130 > windowH-8 && by-134 >= 8 {
			return by - 134
		}
		return by + 44
	}
	return posX, posY
}

// tableToolbar floats over a selected row or column (insert before,
// insert after, align, format, background, delete), over cells selected
// across (merge, split, align, format, background), or over a single
// merged cell holding the caret (split, vertical align, background).
func (e *Editor) tableToolbar(surface ui.Element, layoutUpdate *ui.Signal[uint64], st tableToolbarKey) {
	switch st.mode {
	case tableToolbarCells:
		e.cellToolbar(surface, layoutUpdate, st)
	case tableToolbarLine:
		e.lineToolbar(surface, layoutUpdate, st)
	case tableToolbarMergedCaret:
		e.mergedCellToolbar(surface, layoutUpdate, st)
	default:
		e.tableDanger, e.cellFillOpen, e.cellAlignOpen, e.cellVAlignOpen, e.tableStyleOpen = false, false, false, false, false
	}
}

func (e *Editor) tableDeleteButton(remove string) {
	del := ui.ButtonBase().Key("table:delete").Style(style.Width(24), style.Height(24)).Style(style.Radius(4), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).Label(remove).Tooltip(remove + i18n.Keys(" (⌫)")).KeepFocus()
	del.OnHover(func(in bool) {
		e.tableDanger = in
		e.repaintSurfaces()
	})
	del.Style(style.Hover(style.Background(e.page.DangerCell)))
	del.Children(func() {
		ui.Icon(iconTrash).Style(style.FontSize(18), style.TextColor(e.page.Danger))
	})
	del.OnClick(func() {
		e.deleteTableLine()
	})
}

// Prefer the outside edges of the whole selection, not the last handle.
// If both edges are offscreen, look for a gap between selected lines.
func (e *Editor) multiToolbarPosition(surface ui.Element, d decoration, st tableToolbarKey, w float32) (float32, float32) {
	const height = 40
	const gap = 6
	b := e.surfaceBounds(surface)
	size := ui.Current().Size().Peek()
	top := b.Y + e.Scroll.Y()
	bottom := min(size.Height, top+e.viewport)
	if d.rect.Y < e.Scroll.Y() {
		top = b.Y + e.tableBodyTop(d)
	}
	left, right := max(8, b.X+8), min(size.Width, b.X+b.W)-8
	if right-left < w {
		left, right = 8, size.Width-8
	}
	x := max(left, min(b.X+d.rect.X, right-w))
	lines := st.multi.indices
	first, last := lines[0], lines[len(lines)-1]
	above, below := b.Y+d.rect.Y-tableBarGap-tableBar, b.Y+d.rect.Y+d.rect.H
	if st.rows {
		if last+1 >= len(d.rows) {
			return x, top + gap
		}
		above, below = b.Y+d.rows[first], b.Y+d.rows[last+1]
		if d.rect.Y >= e.Scroll.Y() && above-height-gap < b.Y+d.rect.Y {
			above = b.Y + d.rect.Y - tableBarGap - tableBar
		}
	} else {
		if last+1 >= len(d.cols) {
			return x, top + gap
		}
		x = max(left, min(b.X+d.cols[first], right-w))
	}
	if above-gap-height >= top+4 && above-gap <= bottom {
		return x, above - gap - height
	}
	if below+gap+height <= bottom-4 && below >= top {
		return x, below + gap
	}
	if st.rows {
		start := top
		for _, i := range lines {
			end := min(bottom, b.Y+d.rows[i])
			if end-start >= height+2*gap {
				return x, end - gap - height
			}
			start = max(start, b.Y+d.rows[i+1])
		}
		if bottom-start >= height+2*gap {
			return x, start + gap
		}
	} else {
		// Columns can fill the entire viewport. Prefer a free horizontal
		// interval, otherwise cover as little selected content as possible.
		best := float32(-1)
		start := left
		for _, i := range lines {
			end := b.X + d.cols[i]
			if end-start > best {
				best = end - start
				x = max(left, min(end-gap-w, right-w))
			}
			start = b.X + d.cols[i+1]
		}
		if right-start > best {
			x = max(left, min(start+gap, right-w))
		}
	}
	return x, max(top+4, bottom-height-gap)
}

func (e *Editor) lineToolbar(surface ui.Element, layoutUpdate *ui.Signal[uint64], st tableToolbarKey) {
	before, after, remove := i18n.T("在左侧插入列"), i18n.T("在右侧插入列"), i18n.T("删除列")
	beforeIcon, afterIcon := iconInsertLeft, iconInsertRight
	if st.rows {
		before, after, remove = i18n.T("在上方插入行"), i18n.T("在下方插入行"), i18n.T("删除行")
		beforeIcon, afterIcon = iconInsertAbove, iconInsertBelow
	}
	barW := float32(324)
	if (st.rows && st.index == 0) || (!st.rows && st.index == 0) {
		barW += 30
	}
	if st.canSort {
		barW += 67
	}
	if st.hasCustomWidths {
		barW += 30
	}
	var countLabel string
	var target document.CellSelection = st.r
	if st.multi != nil {
		n := len(st.multi.indices)
		target = document.TableLines{Rows: st.rows, Indices: st.multi.indices}

		countLabel = fmt.Sprintf(i18n.T("已选 %d 列"), n)
		remove = fmt.Sprintf(i18n.T("删除 %d 列"), n)
		if st.rows {
			countLabel = fmt.Sprintf(i18n.T("已选 %d 行"), n)
			remove = fmt.Sprintf(i18n.T("删除 %d 行"), n)
		}
		if st.allLines {
			remove = i18n.T("删除表格")
		}
	}
	barPos := func() (float32, float32) {
		layoutUpdate.Get()
		d, ok := e.tableDecoration(st.tableID)
		if !ok {
			return 8, 8
		}
		if st.multi != nil {
			return e.multiToolbarPosition(surface, d, st, barW)
		}
		if st.rows {
			idx := min(max(0, st.index), max(0, len(d.rows)-2))
			below := d.rows[min(idx+1, len(d.rows)-1)] + 6
			return e.clampTableToolbarRect(surface, d.rect.X, d.rows[idx]-46, below, barW)
		}
		idx := min(max(0, st.index), max(0, len(d.cols)-2))
		above := d.rect.Y - tableBarGap - tableBar - 46
		below := d.rect.Y + d.rect.H + 6
		if top, h := e.stickyTableTop(d); top > d.rect.Y {
			below = top + h + 6
		}
		return e.clampTableToolbarRect(surface, d.cols[idx], above, below, barW)
	}
	posX := func() float32 { x, _ := barPos(); return x }
	posY := func() float32 { _, y := barPos(); return y }
	fillX, fillY := e.tableFillPanelPos(barPos)

	themedOverlay(func() {
		bar := ui.Row().Key("table-toolbar").Style(style.Position(style.Absolute), style.Height(40), style.Padding(0, 8, 0, 8), style.Gap(6), style.Align(style.Center))
		e.popover(bar).Children(func() {
			if st.multi != nil {
				ui.Text(countLabel).Style(style.FontSize(12), style.TextColor(e.page.CodeText))
				ui.Box().Style(style.Width(1), style.Height(20), style.Background(style.Palette.Border))
			} else {
				insert := func(at int) {
					id, rows := st.tableID, st.rows
					e.tableSel, e.tableDanger = tableSelection{}, false
					e.Engine.TableInsert(id, rows, at)
					e.sync()
					e.RequestFocus, e.reveal = true, true
				}
				markButton(e.page, "table:before", beforeIcon, before, false).OnClick(func() {
					insert(st.index)
				})
				markButton(e.page, "table:after", afterIcon, after, false).OnClick(func() {
					insert(st.index + 1)
				})
			}
			e.cellFillButton()
			ui.Box().Style(style.Width(1), style.Height(20)).Style(style.Background(style.Palette.Border))
			markButton(e.page, "table:bold", iconBold, i18n.T("加粗"), st.style.Bold).OnClick(func() {
				e.Engine.ToggleCells(st.tableID, target, "bold")
				e.sync()
				e.Focus()
			})
			e.inlineColorButton(st.style.Color)
			e.cellAlignButtons(surface, "table", st.tableID, target, st.align)
			e.cellVAlignButtons(surface, "table", st.tableID, target, st.valign)
			if st.multi == nil && st.rows && st.index == 0 {
				hdrTip := i18n.T("设为标题行")
				if st.hasHeader {
					hdrTip = i18n.T("取消标题行")
				}
				markButton(e.page, "table:header", iconTableHeader, hdrTip, st.hasHeader).OnClick(func() {
					e.Engine.SetTableHeader(st.tableID, !st.hasHeader)
					e.sync()
					e.Focus()
				})
			}
			if st.multi == nil && !st.rows && st.index == 0 {
				hdrColTip := i18n.T("设为标题列")
				if st.hasHeaderCol {
					hdrColTip = i18n.T("取消标题列")
				}
				markButton(e.page, "table:header-col", iconTableHeaderCol, hdrColTip, st.hasHeaderCol).OnClick(func() {
					e.Engine.SetTableHeaderCol(st.tableID, !st.hasHeaderCol)
					e.sync()
					e.Focus()
				})
			}
			if st.multi == nil {
				e.tableStyleButton(surface, "table", st.tableID, st.tableStyle)
			}
			if st.canSort {
				ui.Box().Style(style.Width(1), style.Height(20)).Style(style.Background(style.Palette.Border))
				// A column sorts the rows below the header by it.
				for _, s := range []struct {
					key, tip string
					icon     *ui.SVG
					desc     bool
				}{{"table:sort-up", i18n.T("按此列升序排序"), iconSortUp, false}, {"table:sort-down", i18n.T("按此列降序排序"), iconSortDown, true}} {
					markButton(e.page, s.key, s.icon, s.tip, false).OnClick(func() {
						id, col := st.tableID, st.index
						e.tableSel, e.tableDanger = tableSelection{}, false
						e.Engine.SortTable(id, col, s.desc)
						e.sync()
						e.Focus()
					})
				}
			}
			if st.hasCustomWidths {
				resetTip := i18n.T("恢复自动列宽")
				if st.hasCustomRowH {
					resetTip = i18n.T("恢复自动宽高")
				}
				markButton(e.page, "table:auto-widths", iconRotateCcw, resetTip, false).OnClick(func() {
					e.leaveLineForTableGesture()
					e.tableDanger = false
					e.Engine.ResetTableSize(st.tableID)
					e.sync()
					e.Focus()
				})
			}
			ui.Box().Style(style.Width(1), style.Height(20)).Style(style.Background(style.Palette.Border))
			e.tableDeleteButton(remove)
		})
		if st.multi != nil {
			// Measure the localized count and controls before looking for a free gap.
			barW, _ = bar.MeasureWithin(1e30, 40)
		}
		bar.Style(style.Left(posX), style.Top(posY))
		e.cellFillPanel(fillX, fillY, st.tableID, target, st.bg)
	})
}

func (e *Editor) cellAlignButtons(surface ui.Element, prefix, tableID string, r document.CellSelection, cur string) {
	c := ui.Current()
	icon := iconAlignLeft
	if cur == "center" {
		icon = iconAlignCenter
	} else if cur == "right" {
		icon = iconAlignRight
	}
	was := e.cellAlignOpen
	shown := ui.NewSignal(was)
	parts := ui.MenuBase(shown)
	b := parts.Trigger
	b.Key(prefix+":align").Style(style.Width(34), style.Height(24), style.Radius(4), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer), style.Hover(style.Background(e.page.Hover))).Label(i18n.T("水平对齐")).Tooltip(i18n.T("水平对齐")).KeepFocus()
	if was {
		b.Style(style.Background(e.page.Hover))
	}
	opts := GlassPopoverMenuButtonOptions(c.Theme(), e.page, ui.PopoverMenuButtonOptions{Open: shown})
	GlassPopupPage(parts, opts, func() Page { return e.page }, nil, nil, func(m *PopupMenu) {
		for _, a := range []struct {
			icon      *ui.SVG
			name, val string
		}{
			{iconAlignLeft, i18n.T("左对齐"), "left"},
			{iconAlignCenter, i18n.T("居中对齐"), "center"},
			{iconAlignRight, i18n.T("右对齐"), "right"},
		} {
			checked := cur == a.val || (a.val == "left" && cur == "")
			GlassCheckMenuItem(m, a.icon, a.name, checked).OnClick(func() {
				e.Engine.SetCellAlign(tableID, r, a.val)
				e.sync()
				e.Focus()
			})
		}
	})
	ui.Watch(shown.Get, func(on, prev bool) {
		e.cellAlignOpen = on
		if on && !prev {
			DismissNativeIME()
			e.cellFillOpen = false
		}
		if !on && prev && !e.focused {
			surface.Focus(ui.FocusOptions{PreventScroll: true})
		}
	})
	b.Children(func() {
		ui.Row().Style(style.Grow(1), style.Gap(2), style.Justify(style.Center), style.Align(style.Center)).Children(func() {
			ui.Icon(icon).Style(style.FontSize(16), style.TextColor(e.page.CodeText))
			ui.Icon(iconChevron).Style(style.FontSize(11), style.TextColor(e.page.Placeholder))
		})
	})
}

func (e *Editor) cellVAlignButtons(surface ui.Element, prefix, tableID string, r document.CellSelection, cur string) {
	c := ui.Current()
	icon := iconAlignTop
	if cur == "middle" {
		icon = iconAlignMiddle
	} else if cur == "bottom" {
		icon = iconAlignBottom
	}
	was := e.cellVAlignOpen
	shown := ui.NewSignal(was)
	parts := ui.MenuBase(shown)
	b := parts.Trigger
	b.Key(prefix+":valign").Style(style.Width(34), style.Height(24), style.Radius(4), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer), style.Hover(style.Background(e.page.Hover))).Label(i18n.T("垂直对齐")).Tooltip(i18n.T("垂直对齐")).KeepFocus()
	if was {
		b.Style(style.Background(e.page.Hover))
	}
	opts := GlassPopoverMenuButtonOptions(c.Theme(), e.page, ui.PopoverMenuButtonOptions{Open: shown})
	GlassPopupPage(parts, opts, func() Page { return e.page }, nil, nil, func(m *PopupMenu) {
		for _, va := range []struct {
			icon      *ui.SVG
			name, val string
		}{
			{iconAlignTop, i18n.T("顶部对齐"), ""},
			{iconAlignMiddle, i18n.T("垂直居中"), "middle"},
			{iconAlignBottom, i18n.T("底部对齐"), "bottom"},
		} {
			GlassCheckMenuItem(m, va.icon, va.name, cur == va.val).OnClick(func() {
				e.Engine.SetCellVAlign(tableID, r, va.val)
				e.sync()
				e.Focus()
			})
		}
	})
	ui.Watch(shown.Get, func(on, prev bool) {
		e.cellVAlignOpen = on
		if on && !prev {
			DismissNativeIME()
			e.cellFillOpen = false
		}
		if !on && prev && !e.focused {
			surface.Focus(ui.FocusOptions{PreventScroll: true})
		}
	})
	b.Children(func() {
		ui.Row().Style(style.Grow(1), style.Gap(2), style.Justify(style.Center), style.Align(style.Center)).Children(func() {
			ui.Icon(icon).Style(style.FontSize(16), style.TextColor(e.page.CodeText))
			ui.Icon(iconChevron).Style(style.FontSize(11), style.TextColor(e.page.Placeholder))
		})
	})
}

type tableStyleItem struct {
	icon  *ui.SVG
	label string
	value string
}

func tableStyleItems() []tableStyleItem {
	return []tableStyleItem{
		{iconTable, i18n.T("默认网格"), document.TableStyleDefault},
		{iconTableStyleHorizontal, i18n.T("横线表"), document.TableStyleHorizontal},
		{iconTableStyleThreeLine, i18n.T("三线表"), document.TableStyleThreeLine},
		{iconTableStyleStriped, i18n.T("间隔条纹"), document.TableStyleStriped},
	}
}

func tableStyleIcon(ts string) *ui.SVG {
	switch document.NormalizeTableStyle(ts) {
	case document.TableStyleHorizontal:
		return iconTableStyleHorizontal
	case document.TableStyleThreeLine:
		return iconTableStyleThreeLine
	case document.TableStyleStriped:
		return iconTableStyleStriped
	default:
		return iconTable
	}
}

type tableStyleColors struct {
	line            style.Color
	softLine        style.Color
	horizHeaderRule style.Color
	threeStrong     style.Color
	threeMid        style.Color
	stripe          style.Color
}

func tableCornerRadius(ts string) float32 {
	switch document.NormalizeTableStyle(ts) {
	case document.TableStyleHorizontal, document.TableStyleThreeLine:
		return 0
	default:
		return 8
	}
}

func tableStylePalette(pg Page, t *ui.Theme) tableStyleColors {
	if t == nil {
		t = ui.LightTheme()
	}
	line := pg.TableLine
	stripe := pg.TableStripe
	if stripe.A == 0 {
		if t.Dark {
			stripe = t.Background.Mix(t.Text, 0.030)
		} else {
			stripe = t.Background.Mix(t.Text, 0.028)
		}
	}
	return tableStyleColors{
		line:            line,
		softLine:        t.Background.Mix(line, 0.72),
		horizHeaderRule: line.Mix(t.Text, 0.16),
		threeStrong:     t.Text.Mix(t.Background, 0.04),
		threeMid:        t.Text.Mix(t.Background, 0.40),
		stripe:          stripe,
	}
}

func tableCellShowsHeaderFill(d decoration) bool {
	if !d.header {
		return false
	}
	switch d.tableStyle {
	case document.TableStyleHorizontal, document.TableStyleThreeLine:
		return false
	default:
		return true
	}
}

func tableCellShowsStripeFill(d decoration, pg Page) bool {
	if d.header || d.tone != "" {
		return false
	}
	switch d.tableStyle {
	case document.TableStyleStriped:
		if d.hasHeaderRow {
			return d.rowIdx >= 1 && d.rowIdx%2 == 0
		}
		return d.rowIdx%2 == 1
	case document.TableStyleDefault:
		return d.rowIdx >= 1 && d.rowIdx%2 == 1 && pg.TableStripe.A > 0
	default:
		return false
	}
}

func tableCellRightRule(d decoration, pal tableStyleColors) (float32, style.Color, bool) {
	if !d.right {
		return 0, style.Color{}, false
	}
	switch d.tableStyle {
	case document.TableStyleHorizontal, document.TableStyleThreeLine:
		return 0, style.Color{}, false
	case document.TableStyleStriped:
		if d.hasHeaderCol && d.colIdx+d.colSpan == 1 {
			return 1, pal.line, true
		}
		return 0, style.Color{}, false
	default:
		return 1, pal.line, true
	}
}

func tableCellBelowRule(d decoration, pal tableStyleColors) (float32, style.Color, bool) {
	if !d.below {
		return 0, style.Color{}, false
	}
	isHeaderBottom := d.hasHeaderRow && d.rowIdx+d.rowSpan == 1
	switch d.tableStyle {
	case document.TableStyleHorizontal:
		if isHeaderBottom {
			return 1.5, pal.horizHeaderRule, true
		}
		return 1, pal.line, true
	case document.TableStyleThreeLine:
		if isHeaderBottom {
			return 1, pal.threeMid, true
		}
		return 0, style.Color{}, false
	case document.TableStyleStriped:
		if isHeaderBottom {
			return 1, pal.line, true
		}
		return 1, pal.softLine, true
	default:
		return 1, pal.line, true
	}
}

func (e *Editor) paintTableOuterFrame(p *ui.Painter, r ui.Rect, d decoration, t *ui.Theme) {
	pal := tableStylePalette(e.page, t)
	switch d.tableStyle {
	case document.TableStyleHorizontal:
		sw, col := float32(1), pal.line
		if d.hasHeaderRow && len(d.rows) <= 2 {
			sw, col = 1.5, pal.horizHeaderRule
		}
		p.Line(r.X, r.Y+r.H, r.X+r.W, r.Y+r.H, sw, col)
	case document.TableStyleThreeLine:
		p.Line(r.X, r.Y+1, r.X+r.W, r.Y+1, 2, pal.threeStrong)
		p.Line(r.X, r.Y+r.H-1, r.X+r.W, r.Y+r.H-1, 2, pal.threeStrong)
	default:
		p.Border(r, pal.line, 1, 8)
	}
}

func (e *Editor) tableStyleButton(surface ui.Element, prefix, tableID, cur string) {
	c := ui.Current()
	cur = document.NormalizeTableStyle(cur)
	was := e.tableStyleOpen
	shown := ui.NewSignal(was)
	parts := ui.MenuBase(shown)
	b := parts.Trigger
	b.Key(prefix+":style").Style(style.Width(34), style.Height(24), style.Radius(4), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer), style.Hover(style.Background(e.page.Hover))).Label(i18n.T("表格样式")).Tooltip(i18n.T("表格样式")).KeepFocus()
	if was {
		b.Style(style.Background(e.page.Hover))
	}
	opts := GlassPopoverMenuButtonOptions(c.Theme(), e.page, ui.PopoverMenuButtonOptions{Open: shown})
	GlassPopupPage(parts, opts, func() Page { return e.page }, nil, nil, func(m *PopupMenu) {
		for _, item := range tableStyleItems() {
			GlassCheckMenuItem(m, item.icon, item.label, cur == item.value).OnClick(func() {
				e.Engine.SetTableStyle(tableID, item.value)
				e.sync()
				e.Focus()
			})
		}
	})
	ui.Watch(shown.Get, func(on, prev bool) {
		e.tableStyleOpen = on
		if on && !prev {
			DismissNativeIME()
			e.cellFillOpen = false
		}
		if !on && prev && !e.focused {
			surface.Focus(ui.FocusOptions{PreventScroll: true})
		}
	})
	b.Children(func() {
		ui.Row().Style(style.Grow(1), style.Gap(2), style.Justify(style.Center), style.Align(style.Center)).Children(func() {
			ui.Icon(tableStyleIcon(cur)).Style(style.FontSize(16), style.TextColor(e.page.CodeText))
			ui.Icon(iconChevron).Style(style.FontSize(11), style.TextColor(e.page.Placeholder))
		})
	})
}

// mergedCellToolbar floats over a single merged cell holding the caret so
// users can split (unmerge) it or adjust alignment and background directly.
func (e *Editor) mergedCellToolbar(surface ui.Element, layoutUpdate *ui.Signal[uint64], st tableToolbarKey) {
	const barW = float32(150)
	barPos := func() (float32, float32) {
		layoutUpdate.Get()
		d, ok := e.tableDecoration(st.tableID)
		if !ok || st.r.Col0 >= len(d.cols)-1 || st.r.Row0 >= len(d.rows)-1 {
			return 8, 8
		}
		spanRows := 1
		if cell := e.blockByID(st.cellID); cell != nil {
			_, spanRows = document.Span(cell)
		}
		above := d.rows[st.r.Row0] - 46
		below := d.rows[min(st.r.Row0+spanRows, len(d.rows)-1)] + 6
		return e.clampTableToolbarRect(surface, d.cols[st.r.Col0], above, below, barW)
	}
	posX := func() float32 { x, _ := barPos(); return x }
	posY := func() float32 { _, y := barPos(); return y }
	fillX, fillY := e.tableFillPanelPos(barPos)

	themedOverlay(func() {
		bar := ui.Row().Key("merged-cell-toolbar").Style(style.Position(style.Absolute), style.Left(posX), style.Top(posY), style.Height(40), style.Padding(0, 8, 0, 8), style.Gap(6), style.Align(style.Center))
		e.popover(bar).Children(func() {
			markButton(e.page, "merged:split", iconSplit, i18n.T("取消合并单元格"), false).OnClick(func() {
				e.Engine.SplitCell(st.cellID)
				e.sync()
				e.Focus()
			})
			e.cellAlignButtons(surface, "merged", st.tableID, st.r, st.align)
			e.cellVAlignButtons(surface, "merged", st.tableID, st.r, st.valign)
			e.cellFillButton()
		})
		e.cellFillPanel(fillX, fillY, st.tableID, st.r, st.bg)
	})
}

// cellToolbar floats over cells selected across: merge, split, alignment,
// inline formatting, and background.
func (e *Editor) cellToolbar(surface ui.Element, layoutUpdate *ui.Signal[uint64], st tableToolbarKey) {
	barW := float32(344)
	if !st.single {
		barW += 30
	}
	if st.merged {
		barW += 30
	}
	barPos := func() (float32, float32) {
		layoutUpdate.Get()
		d, ok := e.tableDecoration(st.tableID)
		if !ok || len(d.cols) <= st.r.Col1+1 || len(d.rows) <= st.r.Row1+1 {
			return 8, 8
		}
		above := d.rows[st.r.Row0] - 46
		below := d.rows[min(st.r.Row1+1, len(d.rows)-1)] + 6
		return e.clampTableToolbarRect(surface, d.cols[st.r.Col0], above, below, barW)
	}
	posX := func() float32 { x, _ := barPos(); return x }
	posY := func() float32 { _, y := barPos(); return y }
	fillX, fillY := e.tableFillPanelPos(barPos)

	themedOverlay(func() {
		bar := ui.Row().Key("cell-toolbar").Style(style.Position(style.Absolute), style.Left(posX), style.Top(posY), style.Height(40), style.Padding(0, 8, 0, 8), style.Gap(6), style.Align(style.Center))
		e.popover(bar).Children(func() {
			if !st.single {
				markButton(e.page, "cell:merge", iconMerge, i18n.T("合并单元格"), false).OnClick(func() {
					e.Engine.MergeCells(st.tableID, st.r)
					e.sync()
					e.Focus()
				})
			}
			if st.merged {
				markButton(e.page, "cell:split", iconSplit, i18n.T("拆分单元格"), false).OnClick(func() {
					table := e.blockByID(st.tableID)
					if table == nil {
						return
					}
					e.Engine.Edit(func() {
						for ri := st.r.Row0; ri <= st.r.Row1 && ri < len(table.Children); ri++ {
							for ci := st.r.Col0; ci <= st.r.Col1 && ci < len(table.Children[ri].Children); ci++ {
								if cell := table.Children[ri].Children[ci]; cell.ColSpan > 1 || cell.RowSpan > 1 {
									e.Engine.SplitCell(cell.ID)
								}
							}
						}
					})
					e.sync()
					e.Focus()
				})
			}
			e.cellFillButton()
			ui.Box().Style(style.Width(1), style.Height(20)).Style(style.Background(style.Palette.Border))
			e.inlineColorButton(st.style.Color)
			e.cellAlignButtons(surface, "cell", st.tableID, st.r, st.align)
			e.cellVAlignButtons(surface, "cell", st.tableID, st.r, st.valign)
			ui.Box().Style(style.Width(1), style.Height(20)).Style(style.Background(style.Palette.Border))
			toggle := func(key string, icon *ui.SVG, tip, mark string, on bool) {
				markButton(e.page, key, icon, tip, on).OnClick(func() {
					e.Engine.ToggleCells(st.tableID, st.r, mark)
					e.sync()
					e.Focus()
				})
			}
			toggle("cell:bold", iconBold, i18n.T("加粗 (⌘B)"), "bold", st.style.Bold)
			toggle("cell:italic", iconItalic, i18n.T("倾斜 (⌘I)"), "italic", st.style.Italic)
			toggle("cell:underline", iconUnderline, i18n.T("下划线 (⌘U)"), "underline", st.style.Underline)
			toggle("cell:strike", iconStrike, i18n.T("删除线 (⇧⌘X)"), "strike", st.style.Strike)
			toggle("cell:code", iconCode, i18n.T("行内代码 (⌘E)"), "code", st.style.Code)
			markButton(e.page, "cell:clear", iconRemoveFormatting, i18n.T("清除样式"), false).OnClick(func() {
				e.Engine.ClearCellsFormatting(st.tableID, st.r)
				e.sync()
				e.Focus()
			})
		})
		e.cellFillPanel(fillX, fillY, st.tableID, st.r, st.bg)
	})
}

// MergeSelectedCells merges the cells the selection runs across.
func (e *Editor) MergeSelectedCells() {
	if id, r, ok := e.cellRange(); ok {
		e.Engine.MergeCells(id, r)
		e.sync()
	}
}

// SplitCaretCell splits the merged cell holding the caret.
func (e *Editor) SplitCaretCell() {
	if cell, ok := e.caretCell(); ok {
		e.Engine.SplitCell(cell.ID)
		e.sync()
	}
}

// SortCaretColumn sorts the table holding the caret by the caret's column.
// It reports whether there was a table it could sort.
func (e *Editor) SortCaretColumn(descending bool) bool {
	cell, ok := e.caretCell()
	if !ok {
		return false
	}
	table, _, col, ok := e.Engine.CellAt(cell.ID)
	if !ok || !e.Doc.CanSortTable(table.ID) {
		return false
	}
	e.Engine.SortTable(table.ID, col, descending)
	e.sync()
	return true
}
