package editor

import (
	"math"
	"slices"
	"sort"

	"github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/textlayout"
	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// ChangeKind classifies an inline or block change marker.
type ChangeKind uint8

const (
	ChangeAdded ChangeKind = iota
	ChangeRemoved
	ChangeFormat // The text is the same; only its formatting changed.
)

// ChangeSpan marks text inside a single leaf block using leaf-local UTF-16
// offsets, matching CommentSpan.
type ChangeSpan struct {
	BlockID    string
	Start, End int
	Kind       ChangeKind
}

// ChangeTarget identifies which part of a block a ChangeBlock marks.
type ChangeTarget uint8

const (
	ChangeBlockWhole ChangeTarget = iota // Whole block, or whole document when BlockID is empty.
	ChangeTableRow                       // One 0-based table row (Row).
	ChangeTableCell                      // One 0-based table cell (Row, Col).
	ChangeCodeLines                      // Inclusive-exclusive 0-based code line range [LineStart, LineEnd).
)

// ChangeBar controls the optional vertical bar drawn in the left margin beside
// a marked block or spanning the whole document.
type ChangeBar uint8

const (
	ChangeBarNone    ChangeBar = iota
	ChangeBarAccent            // Full-strength accent bar (active change).
	ChangeBarMuted             // Softened accent bar (other changes).
	ChangeBarAdded             // Added bar color (added block or whole new document).
	ChangeBarRemoved           // Removed bar color (removed block or whole deleted document).
)

// ChangeBlock marks a whole block, table row, table cell, range of code lines,
// or the whole document when BlockID is empty.
type ChangeBlock struct {
	BlockID   string
	Target    ChangeTarget
	Row       int
	Col       int
	LineStart int
	LineEnd   int
	Kind      ChangeKind
	LeftBar   ChangeBar
	// BarOnly suppresses whole-block fills and removed-text styling, drawing
	// only LeftBar (for example, beside a block that has inline ChangeSpans).
	BarOnly bool
}

// Changes configures all change markers painted on the page. A zero value draws
// nothing and keeps editor layout and painting unchanged.
type Changes struct {
	Spans  []ChangeSpan
	Blocks []ChangeBlock
	// Progress scales marker reveal in [0, 1]. When HasProgress is false and
	// Progress is zero, markers render at full progress (1).
	Progress    float32
	HasProgress bool
}

func (c Changes) empty() bool {
	return len(c.Spans) == 0 && len(c.Blocks) == 0
}

func (c Changes) revealProgress() float32 {
	if !c.HasProgress && c.Progress == 0 {
		return 1
	}
	return min(1, max(0, c.Progress))
}

func sameChanges(a, b Changes) bool {
	return a.Progress == b.Progress &&
		a.HasProgress == b.HasProgress &&
		slices.Equal(a.Spans, b.Spans) &&
		slices.Equal(a.Blocks, b.Blocks)
}

type tableRowKey struct {
	tableID string
	row     int
}

type tableCellKey struct {
	tableID string
	row     int
	col     int
}

type changeIndex struct {
	spansByBlock  map[string][]ChangeSpan
	wholeBlocks   map[string]ChangeBlock
	tableRows     map[tableRowKey]ChangeBlock
	tableRowsByID map[string][]ChangeBlock
	tableCells    map[tableCellKey]ChangeBlock
	tablesTouched map[string]bool
	codeLines     map[string][]ChangeBlock
	docChange     *ChangeBlock
	hasBlockFills bool
	hasLeftBars   bool
}

func (e *Editor) setChanges(c Changes) {
	if sameChanges(e.changes, c) {
		return
	}
	e.changes = Changes{
		Spans:       slices.Clone(c.Spans),
		Blocks:      slices.Clone(c.Blocks),
		Progress:    c.Progress,
		HasProgress: c.HasProgress,
	}
	e.rebuildChangeIndex()
}

func (e *Editor) rebuildChangeIndex() {
	if e.changes.empty() {
		e.hasChanges = false
		e.changeIdx = changeIndex{}
		return
	}
	e.hasChanges = true
	var idx changeIndex
	if len(e.changes.Spans) > 0 {
		idx.spansByBlock = make(map[string][]ChangeSpan, len(e.changes.Spans))
		for _, sp := range e.changes.Spans {
			if sp.BlockID == "" || sp.End <= sp.Start {
				continue
			}
			idx.spansByBlock[sp.BlockID] = append(idx.spansByBlock[sp.BlockID], sp)
		}
	}
	for i := range e.changes.Blocks {
		cb := e.changes.Blocks[i]
		if cb.LeftBar != ChangeBarNone {
			idx.hasLeftBars = true
		}
		if cb.BlockID == "" {
			if cb.Target == ChangeBlockWhole {
				cp := cb
				idx.docChange = &cp
				idx.hasLeftBars = true
			}
			continue
		}
		switch cb.Target {
		case ChangeBlockWhole:
			if idx.wholeBlocks == nil {
				idx.wholeBlocks = make(map[string]ChangeBlock)
			}
			idx.wholeBlocks[cb.BlockID] = cb
			if !cb.BarOnly && (cb.Kind == ChangeAdded || cb.Kind == ChangeRemoved) {
				idx.hasBlockFills = true
			}
		case ChangeTableRow:
			if cb.Row < 0 {
				continue
			}
			if idx.tableRows == nil {
				idx.tableRows = make(map[tableRowKey]ChangeBlock)
				idx.tableRowsByID = make(map[string][]ChangeBlock)
			}
			if idx.tablesTouched == nil {
				idx.tablesTouched = make(map[string]bool)
			}
			idx.tableRows[tableRowKey{cb.BlockID, cb.Row}] = cb
			idx.tableRowsByID[cb.BlockID] = append(idx.tableRowsByID[cb.BlockID], cb)
			idx.tablesTouched[cb.BlockID] = true
		case ChangeTableCell:
			if cb.Row < 0 || cb.Col < 0 {
				continue
			}
			if idx.tableCells == nil {
				idx.tableCells = make(map[tableCellKey]ChangeBlock)
			}
			if idx.tablesTouched == nil {
				idx.tablesTouched = make(map[string]bool)
			}
			idx.tableCells[tableCellKey{cb.BlockID, cb.Row, cb.Col}] = cb
			idx.tablesTouched[cb.BlockID] = true
		case ChangeCodeLines:
			if cb.LineEnd <= cb.LineStart || cb.LineEnd <= 0 {
				continue
			}
			if idx.codeLines == nil {
				idx.codeLines = make(map[string][]ChangeBlock)
			}
			idx.codeLines[cb.BlockID] = append(idx.codeLines[cb.BlockID], cb)
		}
	}
	e.changeIdx = idx
}

func (e *Editor) changeSpansForBlock(blockID string) []ChangeSpan {
	if !e.hasChanges || blockID == "" || len(e.changeIdx.spansByBlock) == 0 {
		return nil
	}
	return e.changeIdx.spansByBlock[blockID]
}

func (e *Editor) changeAccentColor(t *ui.Theme) mygostyle.Color {
	if t != nil && t.Accent != (mygostyle.Color{}) {
		return t.Accent
	}
	return e.page.Marker
}

func (e *Editor) changeBlockFillColor(kind ChangeKind, progress float32) (mygostyle.Color, bool) {
	if progress <= 0 {
		return mygostyle.Color{}, false
	}
	switch kind {
	case ChangeAdded:
		c := scaleColorAlpha(e.page.Changes.AddedBlock, progress)
		return c, c.A > 0
	case ChangeRemoved:
		c := scaleColorAlpha(e.page.Changes.RemovedBlock, progress)
		return c, c.A > 0
	default:
		return mygostyle.Color{}, false
	}
}

func (e *Editor) changeBarColor(bar ChangeBar, t *ui.Theme, progress float32) (mygostyle.Color, bool) {
	if progress <= 0 {
		return mygostyle.Color{}, false
	}
	switch bar {
	case ChangeBarAccent:
		return scaleColorAlpha(e.changeAccentColor(t), progress), true
	case ChangeBarMuted:
		return scaleColorAlpha(e.changeAccentColor(t), 0.40*progress), true
	case ChangeBarAdded:
		return scaleColorAlpha(e.page.Changes.AddedBar, 0.70*progress), true
	case ChangeBarRemoved:
		return scaleColorAlpha(e.page.Changes.RemovedBar, 0.70*progress), true
	default:
		return mygostyle.Color{}, false
	}
}

func clampChangeRange(start, end, leafLen int) (int, int, bool) {
	if leafLen <= 0 {
		return 0, 0, false
	}
	s0 := max(0, min(start, leafLen))
	s1 := max(s0, min(end, leafLen))
	if s0 >= s1 {
		return 0, 0, false
	}
	return s0, s1, true
}

// changeSpanRects returns the layout-local visual line rectangles for sp inside
// row r, clamped safely to r's UTF-16 text length.
func changeSpanRects(r row, sp ChangeSpan) []ui.Rect {
	if r.layout == nil || r.leaf.Block == nil {
		return nil
	}
	leafLen := document.Len(r.leaf.Block.Text())
	s0, s1, ok := clampChangeRange(sp.Start, sp.End, leafLen)
	if !ok {
		return nil
	}
	return r.layout.SelectionRects(ui.TextInputRange{Start: s0, End: s1})
}

// changeSpanVisualRect converts a layout-local line rectangle into surface-space
// highlight bounds (90% line height, centered vertically) with reveal progress.
func changeSpanVisualRect(rc ui.Rect, baseX, baseY, progress float32) ui.Rect {
	h := rc.H * 0.90
	return ui.Rect{
		X: baseX + rc.X,
		Y: baseY + rc.Y + (rc.H-h)/2,
		W: rc.W * progress,
		H: h,
	}
}

func (e *Editor) rowShowsChangeSpans(r row) bool {
	if r.layout == nil || r.leaf.Block == nil {
		return false
	}
	b := r.leaf.Block
	if r.picture != nil && !e.captionVisible(b) {
		return false
	}
	return !r.mathHidden && !r.mermaidHidden && !isWhiteboardBlock(b) &&
		!r.boardEmbed && !r.pdfEmbed && !r.bookEmbed && !r.dbEmbed &&
		r.noteSection == nil && !r.codeFolded
}

// cellChangeBlock resolves the highest-priority ChangeBlock affecting a table
// cell (cell-specific > row-specific > whole-table).
func (e *Editor) cellChangeBlock(tableID, cellID string, rowIdx, colIdx, rowSpan, colSpan int) (ChangeBlock, bool) {
	if !e.hasChanges {
		return ChangeBlock{}, false
	}
	if cb, ok := e.changeIdx.wholeBlocks[cellID]; ok {
		return cb, true
	}
	if len(e.changeIdx.tableCells) > 0 && tableID != "" {
		rSpan := max(1, rowSpan)
		cSpan := max(1, colSpan)
		for dr := range rSpan {
			for dc := range cSpan {
				if cb, ok := e.changeIdx.tableCells[tableCellKey{tableID, rowIdx + dr, colIdx + dc}]; ok {
					return cb, true
				}
			}
		}
	}
	if len(e.changeIdx.tableRows) > 0 && tableID != "" {
		rSpan := max(1, rowSpan)
		for dr := range rSpan {
			if cb, ok := e.changeIdx.tableRows[tableRowKey{tableID, rowIdx + dr}]; ok {
				return cb, true
			}
		}
	}
	if cb, ok := e.changeIdx.wholeBlocks[tableID]; ok {
		return cb, true
	}
	return ChangeBlock{}, false
}

// rowWholeChangeBlock returns the effective non-BarOnly ChangeBlock for row r
// (for whole-block removed text tinting, strikethrough, and list marker color).
func (e *Editor) rowWholeChangeBlock(r row) (ChangeBlock, bool) {
	if !e.hasChanges || r.leaf.Block == nil {
		return ChangeBlock{}, false
	}
	b := r.leaf.Block
	if b.Kind == "cell" {
		if cb, ok := e.changeIdx.wholeBlocks[b.ID]; ok {
			return cb, true
		}
		if e.changeIdx.tablesTouched[r.leaf.Owner] || len(e.changeIdx.wholeBlocks) > 0 {
			if _, rowIdx, colIdx, ok := e.Engine.CellAt(b.ID); ok {
				colSpan, rowSpan := document.Span(b)
				if cb, found := e.cellChangeBlock(r.leaf.Owner, b.ID, rowIdx, colIdx, rowSpan, colSpan); found {
					return cb, true
				}
			}
		}
		return ChangeBlock{}, false
	}
	if cb, ok := e.changeIdx.wholeBlocks[b.ID]; ok {
		return cb, true
	}
	if r.leaf.Owner != "" && r.leaf.Owner != b.ID {
		if cb, ok := e.changeIdx.wholeBlocks[r.leaf.Owner]; ok {
			return cb, true
		}
	}
	return ChangeBlock{}, false
}

func (e *Editor) isWholeRowRemoved(r row) bool {
	if !e.hasChanges || r.leaf.Block == nil || r.leaf.Block.Kind == "code" {
		return false
	}
	cb, ok := e.rowWholeChangeBlock(r)
	return ok && !cb.BarOnly && cb.Kind == ChangeRemoved
}

func (e *Editor) isWholeDocRemoved() bool {
	return e.hasChanges && e.changeIdx.docChange != nil && !e.changeIdx.docChange.BarOnly && e.changeIdx.docChange.Kind == ChangeRemoved
}

// rowHasWholeBlockFill reports whether row r paints a whole-block added or
// removed fill behind its content.
func (e *Editor) rowHasWholeBlockFill(r row) bool {
	cb, ok := e.rowWholeChangeBlock(r)
	return ok && !cb.BarOnly && (cb.Kind == ChangeAdded || cb.Kind == ChangeRemoved)
}

// rowMarkerChangeColor overrides bullet, number, and task checkbox ink when
// the row or whole document is marked as removed.
func (e *Editor) rowMarkerChangeColor(r row, progress float32) (mygostyle.Color, bool) {
	if !e.hasChanges || progress <= 0 {
		return mygostyle.Color{}, false
	}
	if e.isWholeRowRemoved(r) {
		return e.page.Changes.RemovedText, true
	}
	if e.isWholeDocRemoved() {
		return e.page.Caption, true
	}
	return mygostyle.Color{}, false
}

// codeLineKind returns the effective ChangeKind for 0-based logical line lineIdx
// of code block blockID, if marked by ChangeCodeLines or a whole-block ChangeBlock.
func (e *Editor) codeLineKind(blockID string, lineIdx int) (ChangeKind, bool) {
	if !e.hasChanges || blockID == "" || lineIdx < 0 {
		return 0, false
	}
	if list := e.changeIdx.codeLines[blockID]; len(list) > 0 {
		for i := len(list) - 1; i >= 0; i-- {
			cb := list[i]
			if !cb.BarOnly && lineIdx >= max(0, cb.LineStart) && lineIdx < cb.LineEnd && (cb.Kind == ChangeAdded || cb.Kind == ChangeRemoved) {
				return cb.Kind, true
			}
		}
	}
	if cb, ok := e.changeIdx.wholeBlocks[blockID]; ok && !cb.BarOnly && (cb.Kind == ChangeAdded || cb.Kind == ChangeRemoved) {
		return cb.Kind, true
	}
	return 0, false
}

// codeSpanOnMarkedLine reports whether a UTF-16 range inside a code block lies
// on a logical line already marked with a +/- gutter symbol.
func (e *Editor) codeSpanOnMarkedLine(b *document.Block, start int) bool {
	if b == nil || b.Kind != "code" {
		return false
	}
	if len(e.changeIdx.codeLines[b.ID]) == 0 {
		if cb, ok := e.changeIdx.wholeBlocks[b.ID]; !ok || cb.BarOnly || (cb.Kind != ChangeAdded && cb.Kind != ChangeRemoved) {
			return false
		}
	}
	starts := e.codeBlockLineStarts(b)
	if len(starts) == 0 {
		return false
	}
	lineIdx := sort.Search(len(starts), func(i int) bool { return starts[i] > start }) - 1
	if lineIdx < 0 {
		lineIdx = 0
	}
	_, marked := e.codeLineKind(b.ID, lineIdx)
	return marked
}

// codeLogicalLineSpan returns the layout-local vertical range [topY, botY) and
// first visual line height for 0-based logical line lineIdx, accounting for soft
// wrapping when a single logical line spans multiple visual lines.
func codeLogicalLineSpan(r *row, starts []int, lines []textlayout.TextLine, lineIdx int, defaultLineH float32) (topY, botY, firstH float32) {
	s0 := starts[lineIdx]
	nextStart := math.MaxInt
	if lineIdx+1 < len(starts) {
		nextStart = starts[lineIdx+1]
	}
	if len(lines) > 0 {
		first := sort.Search(len(lines), func(i int) bool { return lines[i].Start >= s0 })
		if first < len(lines) && lines[first].Start < nextStart {
			topY = lines[first].Rect.Y
			firstH = max(lines[first].Rect.H, defaultLineH)
			last := first
			for last+1 < len(lines) && lines[last+1].Start < nextStart {
				last++
			}
			botY = lines[last].Rect.Y + max(lines[last].Rect.H, defaultLineH)
			return topY, botY, firstH
		}
	}
	caret := r.layout.Caret(s0)
	h := max(caret.H, defaultLineH)
	return caret.Y, caret.Y + h, h
}

// paintCodeLineChanges paints full-width line fills and fixed gutter +/- signs
// inside a code card body clip. Both stay aligned under soft wrap, horizontal
// scroll, and compact vertical scroll.
func (e *Editor) paintCodeLineChanges(p *ui.Painter, bounds ui.Rect, d decoration, alpha float32) {
	if !e.hasChanges || d.id == "" {
		return
	}
	progress := e.changes.revealProgress()
	if progress <= 0 {
		return
	}
	hasLines := len(e.changeIdx.codeLines[d.id]) > 0
	whole, hasWhole := e.changeIdx.wholeBlocks[d.id]
	hasWholeFill := hasWhole && !whole.BarOnly && (whole.Kind == ChangeAdded || whole.Kind == ChangeRemoved)
	if !hasLines && !hasWholeFill {
		return
	}
	idx, ok := e.rowIDs[d.id]
	if !ok {
		return
	}
	r := e.ensureRow(idx)
	if r.layout == nil || r.leaf.Block == nil {
		return
	}
	starts := e.codeBlockLineStarts(r.leaf.Block)
	if len(starts) == 0 {
		return
	}
	lines := r.layout.Lines()
	z := e.zoomFactor()
	lineH := 22 * z
	gutterX := max(float32(28), 38*z)
	codeLeft := r.x - d.rect.X
	symCenterX := bounds.X + d.rect.X + (gutterX+codeLeft)/2
	symFont := textlayout.Font{Family: e.codeFamily(), Size: 13 * z, Weight: 600}
	_, vClipBox, viewH, _, scrollY, compact := e.codeVScrollFor(*r)
	clip := !e.printing && e.viewport > 0
	visTop := e.Scroll.Y() - 40
	visBot := e.Scroll.Y() + e.viewport + 40
	cs := e.page.Changes

	drawLines := func() {
		for li := range starts {
			kind, marked := e.codeLineKind(d.id, li)
			if !marked {
				continue
			}
			topY, botY, firstH := codeLogicalLineSpan(r, starts, lines, li, lineH)
			lineY := r.y + topY - scrollY
			h := botY - topY
			if compact {
				if topY > scrollY+viewH+24 {
					break
				}
				if botY < scrollY-24 {
					continue
				}
			} else if clip {
				if lineY > visBot {
					break
				}
				if lineY+h < visTop {
					continue
				}
			}
			fill, ok := e.changeBlockFillColor(kind, alpha*progress)
			if ok {
				rowW := max(0, d.rect.W-2) * progress
				if rowW > 0 {
					p.Fill(ui.Rect{X: bounds.X + d.rect.X + 1, Y: bounds.Y + lineY, W: rowW, H: h}, fill, 0)
				}
			}
			sym := "+"
			symCol := scaleColorAlpha(cs.AddedBar, alpha*progress)
			if kind == ChangeRemoved {
				sym = "−"
				symCol = scaleColorAlpha(cs.RemovedBar, alpha*progress)
			}
			tl := e.cachedTextLayout(sym, symFont)
			sw, sh := tl.Size()
			tl.Draw(p, symCenterX-sw/2, bounds.Y+lineY+(firstH-sh)/2, symCol)
		}
	}
	if compact {
		p.Clip(ui.Rect{X: bounds.X + d.rect.X + 1, Y: bounds.Y + vClipBox.Y, W: max(0, d.rect.W-2), H: vClipBox.H}, 0, drawLines)
		return
	}
	drawLines()
}

// paintTableCellChangeFill paints added or removed tint inside a table cell,
// clipped to the table's rounded outer frame and below grid hairlines.
func (e *Editor) paintTableCellChangeFill(p *ui.Painter, cellRect ui.Rect, d decoration, tableFrame ui.Rect, rad, progress float32) {
	if !e.hasChanges || progress <= 0 {
		return
	}
	cb, ok := e.cellChangeBlock(d.ownerID, d.id, d.rowIdx, d.colIdx, d.rowSpan, d.colSpan)
	if !ok || cb.BarOnly {
		return
	}
	fill, ok := e.changeBlockFillColor(cb.Kind, progress)
	if !ok {
		return
	}
	p.Clip(tableFrame, rad, func() {
		p.Fill(ui.Rect{X: cellRect.X, Y: cellRect.Y, W: cellRect.W * progress, H: cellRect.H}, fill, 0)
	})
}

// paintCalloutChangeFill tints a callout block when marked as whole-block added
// or removed.
func (e *Editor) paintCalloutChangeFill(p *ui.Painter, r ui.Rect, id string, progress float32) {
	if !e.hasChanges || progress <= 0 || id == "" {
		return
	}
	cb, ok := e.changeIdx.wholeBlocks[id]
	if !ok || cb.BarOnly {
		return
	}
	fill, ok := e.changeBlockFillColor(cb.Kind, progress)
	if !ok {
		return
	}
	p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W * progress, H: r.H}, fill, 8)
}

// paintQuoteChangeFill tints a quote or blockquote container when marked as
// whole-block added or removed.
func (e *Editor) paintQuoteChangeFill(p *ui.Painter, r ui.Rect, id string, inColumn bool, progress float32) {
	if !e.hasChanges || progress <= 0 || id == "" {
		return
	}
	cb, ok := e.changeIdx.wholeBlocks[id]
	if !ok || cb.BarOnly {
		return
	}
	fill, ok := e.changeBlockFillColor(cb.Kind, progress)
	if !ok {
		return
	}
	z := e.zoomFactor()
	padRight := 7 * z
	if inColumn {
		padRight = min(padRight, columnInset-2)
	}
	padY := 2 * z
	box := ui.Rect{
		X: r.X,
		Y: r.Y - padY,
		W: (r.W + padRight) * progress,
		H: r.H + 2*padY,
	}
	p.Fill(box, fill, 6*z)
}

// changeBlockVisualRect computes the tight visual band of a leaf row (skipping
// heading top margins and trailing inter-block gaps) for fills and left bars.
func (e *Editor) changeBlockVisualRect(r row) ui.Rect {
	z := e.zoomFactor()
	b := r.leaf.Block
	gap := 8 * z
	if e.cardDigest {
		gap = 4 * z
	}
	top := r.y
	bottom := r.rect.Y + r.rect.H - gap
	if b.Kind == "heading" && r.layout != nil {
		_, lh := r.layout.Size()
		bottom = r.y + max(lh, r.size)
	} else if b.Kind == "code" || b.Kind == "callout" || b.Kind == "quote" || b.Kind == "raw" || b.Kind == "rule" {
		top = r.rect.Y
		bottom = r.rect.Y + r.rect.H - gap
	} else if r.picture != nil && !e.captionVisible(b) {
		return r.picture.bounds
	}
	if bottom < top {
		bottom = max(top, r.rect.Y+r.rect.H)
	}
	return ui.Rect{X: r.rect.X, Y: top, W: r.rect.W, H: bottom - top}
}

// paintWholeBlockChangeFills paints rounded block backgrounds for marked leaf
// blocks (paragraphs, headings, lists, toggles, etc.) behind inline layers.
func (e *Editor) paintWholeBlockChangeFills(p *ui.Painter, bounds ui.Rect, rowSlack float32, plan dragPlan, draggedOnly bool, progress float32) {
	if !e.hasChanges || !e.changeIdx.hasBlockFills || progress <= 0 {
		return
	}
	z := e.zoomFactor()
	top, bottom := e.dragPaintWindow(plan, draggedOnly, rowSlack)
	for i := range e.rowSpace.between(top, bottom) {
		r := *e.indexedRow(i)
		if r.leaf.Block == nil || r.rect.Y+r.rect.H < top || r.rect.Y > bottom {
			continue
		}
		if plan.active && e.isDraggedOwner(r.leaf.Owner, plan) != draggedOnly {
			continue
		}
		b := r.leaf.Block
		// Cells, callouts, quotes, and code blocks paint fills inside their own decorations.
		if b.Kind == "cell" || b.Kind == "callout" || b.Kind == "quote" || b.Kind == "code" {
			continue
		}
		cb, ok := e.changeIdx.wholeBlocks[b.ID]
		if !ok || cb.BarOnly {
			continue
		}
		fill, ok := e.changeBlockFillColor(cb.Kind, progress)
		if !ok {
			continue
		}
		dx, dy := e.visualOffset(r)
		vr := e.changeBlockVisualRect(r)
		inCol := r.leaf.Owner != "" && r.leaf.Owner != b.ID
		padX := 7 * z
		if inCol {
			padX = min(padX, columnInset-2)
		}
		padY := 1.5 * z
		box := ui.Rect{
			X: bounds.X + vr.X + dx - padX,
			Y: bounds.Y + vr.Y + dy - padY,
			W: (vr.W + 2*padX) * progress,
			H: vr.H + 2*padY,
		}
		if box.W > 0 && box.H > 0 {
			p.Fill(box, fill, 6*z)
		}
	}
}

// paintChangeLeftBars draws vertical margin bars beside marked blocks, table
// rows, code line ranges, or continuously across the whole document.
func (e *Editor) paintChangeLeftBars(p *ui.Painter, bounds ui.Rect, rowSlack float32, plan dragPlan, draggedOnly bool, t *ui.Theme, progress float32) {
	if !e.hasChanges || !e.changeIdx.hasLeftBars || progress <= 0 {
		return
	}
	z := e.zoomFactor()
	barW := 3 * z
	barRad := 1.5 * z
	barOffset := 15 * z
	top, bottom := e.dragPaintWindow(plan, draggedOnly, rowSlack)

	// Whole-document continuous bar (new or deleted document).
	if !draggedOnly && e.changeIdx.docChange != nil && len(e.handles) > 0 {
		dc := e.changeIdx.docChange
		bar := dc.LeftBar
		if bar == ChangeBarNone {
			if dc.Kind == ChangeRemoved {
				bar = ChangeBarRemoved
			} else {
				bar = ChangeBarAdded
			}
		}
		if col, ok := e.changeBarColor(bar, t, progress); ok {
			docTop := e.indexedHandle(0).top
			if len(e.rows) > 0 {
				r0 := e.indexedRow(0)
				if r0.leaf.Block != nil && r0.leaf.Block.Kind == "heading" {
					docTop = max(docTop, r0.y)
				} else if r0.rect.Y > docTop {
					docTop = r0.rect.Y
				}
			}
			docBot := max(docTop, e.contentEnd-8*z)
			fullH := (docBot - docTop) * progress
			barEnd := docTop + fullH
			visTop := max(docTop, top)
			visBot := min(barEnd, bottom)
			if visBot > visTop {
				p.Fill(ui.Rect{
					X: bounds.X + e.padding - barOffset,
					Y: bounds.Y + visTop,
					W: barW,
					H: visBot - visTop,
				}, col, barRad)
			}
		}
	}

	// Track containers/decorations that already draw a bar so child rows do not duplicate.
	drawn := make(map[string]bool)

	// Decorations: tables (row bars & whole-table bars), blockquotes, callouts, code blocks.
	for i := range e.decorationSpace.between(top, bottom) {
		d := *e.indexedDecoration(i)
		if d.id == "" || d.rect.Y+d.rect.H < top || d.rect.Y > bottom {
			continue
		}
		if plan.active && e.isDraggedOwner(d.ownerID, plan) != draggedOnly {
			continue
		}
		ddx, ddy := e.decorationOffset(d)
		switch d.kind {
		case "table":
			// Per-row bars beside table rows.
			if rowChanges := e.changeIdx.tableRowsByID[d.id]; len(rowChanges) > 0 && len(d.rows) > 1 {
				for _, cb := range rowChanges {
					if cb.LeftBar == ChangeBarNone || cb.Row < 0 || cb.Row+1 >= len(d.rows) {
						continue
					}
					col, ok := e.changeBarColor(cb.LeftBar, t, progress)
					if !ok {
						continue
					}
					rdy := e.tableRowVisualDY(d.id, cb.Row)
					ry := d.rows[cb.Row] + ddy + rdy
					rh := d.rows[cb.Row+1] - d.rows[cb.Row]
					inset := min(4*z, rh*0.2)
					bh := max(2, rh-2*inset) * progress
					p.Fill(ui.Rect{
						X: bounds.X + d.rect.X + ddx - 11*z,
						Y: bounds.Y + ry + inset,
						W: barW,
						H: bh,
					}, col, barRad)
				}
			}
			if cb, ok := e.changeIdx.wholeBlocks[d.id]; ok && cb.LeftBar != ChangeBarNone {
				if col, ok := e.changeBarColor(cb.LeftBar, t, progress); ok {
					p.Fill(ui.Rect{
						X: bounds.X + d.rect.X + ddx - 11*z,
						Y: bounds.Y + d.rect.Y + ddy,
						W: barW,
						H: d.rect.H * progress,
					}, col, barRad)
				}
				drawn[d.id] = true
			}
		case "quote", "callout", "code", "raw":
			if cb, ok := e.changeIdx.wholeBlocks[d.id]; ok && cb.LeftBar != ChangeBarNone {
				if col, ok := e.changeBarColor(cb.LeftBar, t, progress); ok {
					p.Fill(ui.Rect{
						X: bounds.X + d.rect.X + ddx - barOffset,
						Y: bounds.Y + d.rect.Y + ddy,
						W: barW,
						H: d.rect.H * progress,
					}, col, barRad)
				}
				drawn[d.id] = true
			}
			if d.kind == "code" && !d.codeFolded {
				if list := e.changeIdx.codeLines[d.id]; len(list) > 0 {
					if idx, ok := e.rowIDs[d.id]; ok {
						r := e.ensureRow(idx)
						if r.layout != nil && r.leaf.Block != nil {
							starts := e.codeBlockLineStarts(r.leaf.Block)
							lines := r.layout.Lines()
							_, _, _, _, scrollY, _ := e.codeVScrollFor(*r)
							for _, cb := range list {
								if cb.LeftBar == ChangeBarNone {
									continue
								}
								col, ok := e.changeBarColor(cb.LeftBar, t, progress)
								if !ok {
									continue
								}
								l0 := max(0, cb.LineStart)
								l1 := min(len(starts), cb.LineEnd)
								if l0 >= l1 {
									continue
								}
								topY, _, _ := codeLogicalLineSpan(r, starts, lines, l0, 22*z)
								_, botY, _ := codeLogicalLineSpan(r, starts, lines, l1-1, 22*z)
								y0 := r.y + topY - scrollY
								h := max(2, botY-topY) * progress
								p.Fill(ui.Rect{
									X: bounds.X + d.rect.X + ddx - barOffset,
									Y: bounds.Y + y0 + ddy,
									W: barW,
									H: h,
								}, col, barRad)
							}
						}
					}
				}
			}
		}
	}

	// Leaf rows (paragraphs, headings, lists, toggles, etc.).
	for i := range e.rowSpace.between(top, bottom) {
		r := *e.indexedRow(i)
		if r.leaf.Block == nil || r.rect.Y+r.rect.H < top || r.rect.Y > bottom {
			continue
		}
		if plan.active && e.isDraggedOwner(r.leaf.Owner, plan) != draggedOnly {
			continue
		}
		b := r.leaf.Block
		if b.Kind == "cell" || drawn[b.ID] {
			continue
		}
		cb, ok := e.changeIdx.wholeBlocks[b.ID]
		if !ok || cb.LeftBar == ChangeBarNone {
			continue
		}
		col, ok := e.changeBarColor(cb.LeftBar, t, progress)
		if !ok {
			continue
		}
		dx, dy := e.visualOffset(r)
		vr := e.changeBlockVisualRect(r)
		p.Fill(ui.Rect{
			X: bounds.X + vr.X + dx - barOffset,
			Y: bounds.Y + vr.Y + dy,
			W: barW,
			H: max(2, vr.H) * progress,
		}, col, barRad)
		drawn[b.ID] = true
	}
}

// paintRowChangeSpansBackground draws the translucent green/red inline fills
// behind text selection, comments, and glyphs so all overlays stay legible.
func (e *Editor) paintRowChangeSpansBackground(p *ui.Painter, bounds ui.Rect, r row, dx, dy, scrollX, scrollY, progress float32) {
	if !e.hasChanges || progress <= 0 || !e.rowShowsChangeSpans(r) {
		return
	}
	spans := e.changeSpansForBlock(r.leaf.Block.ID)
	if len(spans) == 0 {
		return
	}
	z := e.zoomFactor()
	isCode := r.leaf.Block.Kind == "code"
	rad := 4 * z
	var padX float32
	if isCode {
		rad = 3 * z
		padX = 1 * z
	}
	baseX := bounds.X + r.x + dx - scrollX
	baseY := bounds.Y + r.y + dy - scrollY
	cs := e.page.Changes
	for _, sp := range spans {
		var fill mygostyle.Color
		switch sp.Kind {
		case ChangeAdded:
			fill = cs.AddedSpan
		case ChangeRemoved:
			fill = cs.RemovedSpan
		default:
			continue
		}
		if fill.A == 0 {
			continue
		}
		for _, rc := range changeSpanRects(r, sp) {
			if rc.W <= 0 || rc.H <= 0 {
				continue
			}
			box := changeSpanVisualRect(rc, baseX, baseY, progress)
			if padX > 0 {
				box.X -= padX
				box.W += 2 * padX * progress
			}
			if box.W > 0 {
				p.Fill(box, fill, rad)
			}
		}
	}
}

// drawRowForeground paints row r's foreground glyphs, recoloring removed blocks,
// whole-document deletions, or inline ChangeRemoved spans without reshaping.
func (e *Editor) drawRowForeground(p *ui.Painter, r row, x, y float32, ink mygostyle.Color, progress float32) {
	if !e.hasChanges || progress <= 0 || r.layout == nil || r.leaf.Block == nil {
		r.layout.TextLayout.DrawForeground(p, x, y, ink)
		return
	}
	leafLen := document.Len(r.leaf.Block.Text())
	if e.isWholeRowRemoved(r) {
		tint := e.page.Changes.RemovedText
		if progress < 1 {
			tint = ink.Mix(tint, progress)
		}
		if leafLen == 0 {
			r.layout.TextLayout.DrawForeground(p, x, y, tint)
			return
		}
		v1 := r.layout.visual(leafLen, true)
		r.layout.TextLayout.DrawForegroundTinted(p, x, y, ink, tint, []ui.TextInputRange{{Start: 0, End: v1}})
		return
	}
	if e.isWholeDocRemoved() {
		tint := e.page.Caption
		if progress < 1 {
			tint = ink.Mix(tint, progress)
		}
		if leafLen == 0 {
			r.layout.TextLayout.DrawForeground(p, x, y, tint)
			return
		}
		v1 := r.layout.visual(leafLen, true)
		r.layout.TextLayout.DrawForegroundTinted(p, x, y, ink, tint, []ui.TextInputRange{{Start: 0, End: v1}})
		return
	}
	spans := e.changeSpansForBlock(r.leaf.Block.ID)
	if len(spans) == 0 {
		r.layout.TextLayout.DrawForeground(p, x, y, ink)
		return
	}
	var removed []ui.TextInputRange
	for _, sp := range spans {
		if sp.Kind != ChangeRemoved {
			continue
		}
		s0, s1, ok := clampChangeRange(sp.Start, sp.End, leafLen)
		if !ok {
			continue
		}
		if e.codeSpanOnMarkedLine(r.leaf.Block, s0) {
			continue
		}
		v0, v1 := r.layout.visual(s0, false), r.layout.visual(s1, true)
		if v0 < v1 {
			removed = append(removed, ui.TextInputRange{Start: v0, End: v1})
		}
	}
	if len(removed) == 0 {
		r.layout.TextLayout.DrawForeground(p, x, y, ink)
		return
	}
	tint := e.page.Changes.RemovedText
	if progress < 1 {
		tint = ink.Mix(tint, progress)
	}
	r.layout.TextLayout.DrawForegroundTinted(p, x, y, ink, tint, removed)
}

// paintRowChangeSpansForeground draws non-color-only cues over row glyphs:
// strikethrough lines for removed blocks or spans and dotted underlines for
// format-only spans.
func (e *Editor) paintRowChangeSpansForeground(p *ui.Painter, bounds ui.Rect, r row, dx, dy, scrollX, scrollY float32, t *ui.Theme, progress float32) {
	if !e.hasChanges || progress <= 0 || !e.rowShowsChangeSpans(r) {
		return
	}
	z := e.zoomFactor()
	baseX := bounds.X + r.x + dx - scrollX
	baseY := bounds.Y + r.y + dy - scrollY
	strikeCol := scaleColorAlpha(e.page.Changes.RemovedText, 0.85*progress)
	strikeH := max(float32(1), 1.2*z)

	wholeRemoved := e.isWholeRowRemoved(r)
	if wholeRemoved {
		for _, line := range r.layout.Lines() {
			if line.Rect.W <= 0 || line.Rect.H <= 0 {
				continue
			}
			w := line.Rect.W * progress
			if w <= 0 {
				continue
			}
			sy := baseY + line.Rect.Y + line.Rect.H*0.54 - strikeH/2
			p.Fill(ui.Rect{X: baseX + line.Rect.X, Y: sy, W: w, H: strikeH}, strikeCol, 0)
		}
	}

	spans := e.changeSpansForBlock(r.leaf.Block.ID)
	if len(spans) == 0 {
		return
	}
	formatCol := scaleColorAlpha(e.changeAccentColor(t), progress)
	dotR := max(float32(0.75), 0.95*z)
	dotStep := max(float32(3), 5.0*z)

	for _, sp := range spans {
		switch sp.Kind {
		case ChangeRemoved:
			if wholeRemoved {
				continue
			}
			leafLen := document.Len(r.leaf.Block.Text())
			s0, _, ok := clampChangeRange(sp.Start, sp.End, leafLen)
			if !ok || e.codeSpanOnMarkedLine(r.leaf.Block, s0) {
				continue
			}
			for _, rc := range changeSpanRects(r, sp) {
				if rc.W <= 0 || rc.H <= 0 {
					continue
				}
				w := rc.W * progress
				if w <= 0 {
					continue
				}
				sy := baseY + rc.Y + rc.H*0.54 - strikeH/2
				p.Fill(ui.Rect{X: baseX + rc.X, Y: sy, W: w, H: strikeH}, strikeCol, 0)
			}
		case ChangeFormat:
			for _, rc := range changeSpanRects(r, sp) {
				if rc.W <= 0 || rc.H <= 0 {
					continue
				}
				x0 := baseX + rc.X
				x1 := x0 + rc.W*progress
				cy := baseY + rc.Y + rc.H - 1.0*z
				for cx := x0 + dotR; cx <= x1-dotR*0.25; cx += dotStep {
					p.Fill(ui.Rect{X: cx - dotR, Y: cy - dotR, W: 2 * dotR, H: 2 * dotR}, formatCol, dotR)
				}
			}
		}
	}
}
