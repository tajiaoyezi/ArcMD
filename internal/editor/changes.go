package editor

import (
	"maps"
	"math"
	"slices"
	"sort"
	"time"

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
	ChangeBarPending           // Orange bar (a conflict nobody decided yet).
	ChangeBarDecided           // Softened added bar (a conflict that was decided).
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
	// Bars draws one bar beside each of these stretches of the page, however
	// many blocks and slots it has.
	Bars []PlaceBar
	// Notes says in a few words, after the last line of a text block, what
	// changed about its formatting. It is keyed by block ID.
	Notes map[string]string
	// CodeNumbers replaces the line numbers of a code block, by block ID: one
	// number a line, 0 for none.
	CodeNumbers map[string][]int
	// Numbers replaces the numbers a page would count by itself.
	Numbers *Numbers
	// Progress scales marker reveal in [0, 1]. When HasProgress is false and
	// Progress is zero, markers render at full progress (1).
	Progress    float32
	HasProgress bool
	// Since makes the marks draw themselves in, each top-level block from
	// Since plus its delay in Delays on. The zero time shows them at once.
	Since  time.Time
	Delays map[string]time.Duration
}

func (c Changes) empty() bool {
	return len(c.Spans) == 0 && len(c.Blocks) == 0 && len(c.Bars) == 0 && len(c.Notes) == 0 && len(c.CodeNumbers) == 0 && c.Numbers == nil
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
		a.Numbers == b.Numbers &&
		a.Since.Equal(b.Since) &&
		slices.Equal(a.Spans, b.Spans) &&
		slices.Equal(a.Blocks, b.Blocks) &&
		slices.EqualFunc(a.Bars, b.Bars, PlaceBar.equal) &&
		maps.Equal(a.Notes, b.Notes) &&
		maps.Equal(a.Delays, b.Delays) &&
		maps.EqualFunc(a.CodeNumbers, b.CodeNumbers, slices.Equal[[]int])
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
	codeKinds     map[string][]codeLineRange
	docChange     *ChangeBlock
	hasBlockFills bool
	hasLeftBars   bool
}

// codeLineRange is a stretch of lines from start to end of one kind.
type codeLineRange struct {
	start, end int
	kind       ChangeKind
}

// codeLineRanges puts the marks of a code block's lines in order, none of them
// over another: where marks lie over each other, the last one counts.
func codeLineRanges(marks []ChangeBlock) []codeLineRange {
	var edges []int
	for _, m := range marks {
		if m.tintsLines() {
			edges = append(edges, max(0, m.LineStart), m.LineEnd)
		}
	}
	slices.Sort(edges)
	edges = slices.Compact(edges)
	kinds, marked := make([]ChangeKind, len(edges)), make([]bool, len(edges))
	for _, m := range marks {
		if !m.tintsLines() {
			continue
		}
		from, _ := slices.BinarySearch(edges, max(0, m.LineStart))
		for i := from; edges[i] < m.LineEnd; i++ {
			kinds[i], marked[i] = m.Kind, true
		}
	}
	var out []codeLineRange
	for i := range edges {
		if marked[i] {
			out = append(out, codeLineRange{edges[i], edges[i+1], kinds[i]})
		}
	}
	return out
}

// tintsLines says that b colors the lines it marks.
func (b ChangeBlock) tintsLines() bool {
	return !b.BarOnly && b.LineEnd > max(0, b.LineStart) && (b.Kind == ChangeAdded || b.Kind == ChangeRemoved)
}

func (e *Editor) setChanges(c Changes) {
	if sameChanges(e.changes, c) {
		return
	}
	if e.changes.Numbers != c.Numbers {
		e.notesDoc = nil
	}
	e.changes = Changes{
		Spans:       slices.Clone(c.Spans),
		Blocks:      slices.Clone(c.Blocks),
		Bars:        slices.Clone(c.Bars),
		Notes:       maps.Clone(c.Notes),
		CodeNumbers: maps.Clone(c.CodeNumbers),
		Numbers:     c.Numbers,
		Progress:    c.Progress,
		HasProgress: c.HasProgress,
		Since:       c.Since,
		Delays:      maps.Clone(c.Delays),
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
	idx := changeIndex{hasLeftBars: len(e.changes.Bars) > 0}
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
	if len(idx.codeLines) > 0 {
		idx.codeKinds = make(map[string][]codeLineRange, len(idx.codeLines))
		for id, marks := range idx.codeLines {
			idx.codeKinds[id] = codeLineRanges(marks)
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

// changeSpansInView returns the changes of row r that show with its text at y
// in the window. Most of a long code block is above and below the screen.
func (e *Editor) changeSpansInView(p *ui.Painter, r row, y float32) []ChangeSpan {
	spans := e.changeSpansForBlock(r.leaf.Block.ID)
	if len(spans) == 0 {
		return nil
	}
	view := p.Visible()
	shown := r.layout.TextBetween(view.Y-y, view.Y+view.H-y)
	var out []ChangeSpan
	for _, sp := range spans {
		if sp.End > shown.Start && sp.Start < shown.End {
			out = append(out, sp)
		}
	}
	return out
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
	case ChangeBarPending:
		return scaleColorAlpha(e.page.Changes.PendingBar, progress), true
	case ChangeBarDecided:
		return scaleColorAlpha(e.page.Changes.AddedBar, 0.60*progress), true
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
	s0, s1, ok := clampChangeRange(sp.Start, sp.End, r.leaf.End-r.leaf.Start)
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
		if len(e.changeIdx.tablesTouched)+len(e.changeIdx.wholeBlocks) > 0 {
			if table, rowIdx, colIdx, ok := e.Engine.CellAt(b.ID); ok {
				colSpan, rowSpan := document.Span(b)
				return e.cellChangeBlock(table.ID, b.ID, rowIdx, colIdx, rowSpan, colSpan)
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
		if owner := e.blockByID(r.leaf.Owner); owner != nil && len(e.changeIdx.wholeBlocks) > 0 {
			cb, _ := e.markAround(owner, b)
			return cb, cb.BlockID != ""
		}
	}
	return ChangeBlock{}, false
}

// markAround finds b inside parent and returns the mark of the block it stands
// in, which may be deeper than a top-level one: a quote in a column.
func (e *Editor) markAround(parent, b *document.Block) (mark ChangeBlock, found bool) {
	for _, child := range parent.Children {
		if child == b {
			return ChangeBlock{}, true
		}
		if mark, found := e.markAround(child, b); found {
			if mark.BlockID == "" {
				mark = e.changeIdx.wholeBlocks[child.ID]
			}
			return mark, true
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
	progress = e.markProgress(r.leaf.Owner, progress)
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
	ranges := e.changeIdx.codeKinds[blockID]
	if i := sort.Search(len(ranges), func(i int) bool { return ranges[i].end > lineIdx }); i < len(ranges) && ranges[i].start <= lineIdx {
		return ranges[i].kind, true
	}
	if cb, ok := e.changeIdx.wholeBlocks[blockID]; ok && !cb.BarOnly && (cb.Kind == ChangeAdded || cb.Kind == ChangeRemoved) {
		return cb.Kind, true
	}
	return 0, false
}

// markedLineStarts returns where the lines of code block b begin, nothing when
// none of them has a +/- gutter symbol.
func (e *Editor) markedLineStarts(b *document.Block) []int {
	if b == nil || b.Kind != "code" {
		return nil
	}
	if len(e.changeIdx.codeLines[b.ID]) == 0 {
		if cb, ok := e.changeIdx.wholeBlocks[b.ID]; !ok || cb.BarOnly || (cb.Kind != ChangeAdded && cb.Kind != ChangeRemoved) {
			return nil
		}
	}
	return e.codeBlockLineStarts(b)
}

// onMarkedLine reports whether the text at UTF-16 offset at of a code block
// lies on a line with a +/- gutter symbol. starts are its markedLineStarts.
func (e *Editor) onMarkedLine(blockID string, starts []int, at int) bool {
	if len(starts) == 0 {
		return false
	}
	line := sort.Search(len(starts), func(i int) bool { return starts[i] > at }) - 1
	_, marked := e.codeLineKind(blockID, max(0, line))
	return marked
}

// codeLogicalLineSpan returns the layout-local vertical range [topY, botY) and
// first visual line height for 0-based logical line lineIdx, accounting for soft
// wrapping when a single logical line spans multiple visual lines.
func codeLogicalLineSpan(r *row, starts []int, lineIdx int, defaultLineH float32) (topY, botY, firstH float32) {
	end := r.leaf.End - r.leaf.Start
	if lineIdx+1 < len(starts) {
		end = starts[lineIdx+1] - 1
	}
	first, last := r.layout.LineOf(starts[lineIdx]), r.layout.LineOf(end)
	return first.Y, last.Y + max(last.H, defaultLineH), max(first.H, defaultLineH)
}

// paintCodeLineChanges paints full-width line fills and fixed gutter +/- signs
// inside a code card body clip. Both stay aligned under soft wrap, horizontal
// scroll, and compact vertical scroll.
func (e *Editor) paintCodeLineChanges(p *ui.Painter, bounds ui.Rect, d decoration, alpha float32) {
	if !e.hasChanges || d.id == "" {
		return
	}
	progress := e.markProgress(d.ownerID, e.changes.revealProgress())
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

	first := 0
	if compact || clip {
		top := visTop - r.y
		if compact {
			top = scrollY - 24
		}
		first = sort.Search(len(starts), func(li int) bool {
			_, botY, _ := codeLogicalLineSpan(r, starts, li, lineH)
			return botY >= top
		})
	}
	drawLines := func() {
		for li := first; li < len(starts); li++ {
			kind, marked := e.codeLineKind(d.id, li)
			if !marked {
				continue
			}
			topY, botY, firstH := codeLogicalLineSpan(r, starts, li, lineH)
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
	progress = e.markProgress(d.ownerID, progress)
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
func (e *Editor) paintCalloutChangeFill(p *ui.Painter, r ui.Rect, id, owner string, progress float32) {
	progress = e.markProgress(owner, progress)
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
func (e *Editor) paintQuoteChangeFill(p *ui.Painter, r ui.Rect, id, owner string, inColumn bool, progress float32) {
	progress = e.markProgress(owner, progress)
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
	} else if r.picture != nil {
		if !e.captionVisible(b) {
			return r.picture.bounds
		}
		top = r.picture.bounds.Y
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
		if b.Kind == "cell" || b.Kind == "callout" || b.Kind == "quote" || isNormalCodeBlock(b) {
			continue
		}
		cb, ok := e.changeIdx.wholeBlocks[b.ID]
		if !ok || cb.BarOnly {
			continue
		}
		progress := e.markProgress(r.leaf.Owner, progress)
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
		progress := e.markProgress("", progress)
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
			docBot := max(docTop, e.handleBottom(len(e.handles)-1)-8*z)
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
		progress := e.markProgress(d.ownerID, progress)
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
								topY, _, _ := codeLogicalLineSpan(r, starts, l0, 22*z)
								_, botY, _ := codeLogicalLineSpan(r, starts, l1-1, 22*z)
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
		progress := e.markProgress(r.leaf.Owner, progress)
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
	if !draggedOnly {
		e.paintPlaceBars(p, bounds, top, bottom, t, progress)
	}
}

// paintRowChangeSpansBackground draws the translucent green/red inline fills
// behind text selection, comments, and glyphs so all overlays stay legible.
func (e *Editor) paintRowChangeSpansBackground(p *ui.Painter, bounds ui.Rect, r row, dx, dy, scrollX, scrollY, progress float32) {
	progress = e.markProgress(r.leaf.Owner, progress)
	if !e.hasChanges || progress <= 0 || !e.rowShowsChangeSpans(r) {
		return
	}
	baseX := bounds.X + r.x + dx - scrollX
	baseY := bounds.Y + r.y + dy - scrollY
	spans := e.changeSpansInView(p, r, baseY)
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
	progress = e.markProgress(r.leaf.Owner, progress)
	if !e.hasChanges || progress <= 0 || r.layout == nil || r.leaf.Block == nil {
		r.layout.TextLayout.DrawForeground(p, x, y, ink)
		return
	}
	leafLen := r.leaf.End - r.leaf.Start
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
	spans := e.changeSpansInView(p, r, y)
	if len(spans) == 0 {
		r.layout.TextLayout.DrawForeground(p, x, y, ink)
		return
	}
	lines := e.markedLineStarts(r.leaf.Block)
	var removed []ui.TextInputRange
	for _, sp := range spans {
		if sp.Kind != ChangeRemoved {
			continue
		}
		s0, s1, ok := clampChangeRange(sp.Start, sp.End, leafLen)
		if !ok {
			continue
		}
		if e.onMarkedLine(r.leaf.Block.ID, lines, s0) {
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
	progress = e.markProgress(r.leaf.Owner, progress)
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

	spans := e.changeSpansInView(p, r, baseY)
	if len(spans) == 0 {
		return
	}
	lines := e.markedLineStarts(r.leaf.Block)
	formatCol := scaleColorAlpha(e.changeAccentColor(t), progress)
	dotR := max(float32(0.75), 0.95*z)
	dotStep := max(float32(3), 5.0*z)

	for _, sp := range spans {
		if sp.Kind != ChangeFormat {
			// A picture covers what is painted behind the text.
			frame := e.page.Changes.AddedBar
			if sp.Kind == ChangeRemoved {
				frame = e.page.Changes.RemovedBar
			}
			for i := range r.layout.objects {
				if o := &r.layout.objects[i]; o.hasImage && o.start >= sp.Start && o.end <= sp.End {
					p.Border(o.imageBounds(baseX, baseY), scaleColorAlpha(frame, 0.70*progress), 2*z, 3*z)
				}
			}
		}
		switch sp.Kind {
		case ChangeRemoved:
			if wholeRemoved {
				continue
			}
			s0, _, ok := clampChangeRange(sp.Start, sp.End, r.leaf.End-r.leaf.Start)
			if !ok || e.onMarkedLine(r.leaf.Block.ID, lines, s0) {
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

// Slot reserves vertical space between top-level blocks for a host-provided
// native control. Slots are purely layout overlays: they never enter the
// document model, undo history, find, copy, word count, Markdown export,
// print/PDF output, or static thumbnails.
type Slot struct {
	Key    string  // stable identity: preserves focus, caret, and typed text
	Before string  // ID of top-level block it stands before; "" appends at the end
	Height float32 // height to reserve in unzoomed DIPs
	// Fit takes the height of what Build mounted once it was laid out; Height
	// stands in until then. What is mounted has its own size at any zoom of the
	// page, so here Height, Lead and Tail are DIPs of the window.
	Fit bool
	// Lead and Tail are the room above and below the content that Height
	// includes: a Place starts and ends inside them.
	Lead, Tail float32
	Build      func() // mounts the control inside the reserved area
}

type slotSpec struct {
	key    string
	before string
	height float32
}

type laidSlot struct {
	key          string
	before       string
	baseH        float32
	y            float32
	h            float32
	beforeHandle int
	afterHandle  int
	rowStart     int
	decStart     int
	resStart     int
	foldStart    int
	outStart     int
	yApplied     float64
}

func sanitizeSlotHeight(h float32) float32 {
	if h <= 0 || math.IsNaN(float64(h)) || math.IsInf(float64(h), 0) {
		return 0
	}
	return h
}

func (e *Editor) setSlots(slots []Slot) {
	if len(slots) == 0 {
		e.slots = nil
		if e.slotBuilds != nil {
			clear(e.slotBuilds)
		}
		return
	}
	seen := make(map[string]bool, len(slots))
	clean := make([]Slot, 0, len(slots))
	if e.slotBuilds == nil {
		e.slotBuilds = make(map[string]func(), len(slots))
	} else {
		clear(e.slotBuilds)
	}
	for _, sl := range slots {
		if sl.Key == "" || seen[sl.Key] {
			continue
		}
		seen[sl.Key] = true
		sl.Height = sanitizeSlotHeight(sl.Height)
		if sl.Fit {
			if fit := e.slotFit[sl.Key]; fit > 0 {
				sl.Height = fit
			}
			sl.Height /= e.zoomFactor()
		}
		clean = append(clean, sl)
		if sl.Build != nil {
			e.slotBuilds[sl.Key] = sl.Build
		}
	}
	e.slots = clean
	for key := range e.slotFit {
		if !seen[key] {
			delete(e.slotFit, key)
		}
	}
}

// slotsDisabled reports whether slots should be omitted from layout and
// mounting (print, PDF/image export, and static preview thumbnails).
func (e *Editor) slotsDisabled(o Options) bool {
	return e.printing || o.StaticPreviewHeight > 0
}

// classifySlotChange compares the current normalized slots against the spec
// from the last layout, distinguishing no-op, height-only updates, and
// structural changes (added, removed, reordered, or retargeted slots).
func (e *Editor) classifySlotChange(o Options) (same bool, heightsOnly bool) {
	disabled := e.slotsDisabled(o)
	if disabled != e.laidSlotsDisabled {
		if len(e.slots) == 0 && len(e.laidSlotSpec) == 0 {
			return true, false
		}
		return false, false
	}
	if disabled {
		return true, false
	}
	if len(e.slots) != len(e.laidSlotSpec) {
		return false, false
	}
	heightsMatch := true
	for i, sl := range e.slots {
		prev := e.laidSlotSpec[i]
		if sl.Key != prev.key || sl.Before != prev.before {
			return false, false
		}
		if sl.Height != prev.height {
			heightsMatch = false
		}
	}
	if heightsMatch {
		return true, false
	}
	return false, true
}

func (e *Editor) buildSlotGroups(o Options) map[string][]Slot {
	if e.slotsDisabled(o) || len(e.slots) == 0 {
		return nil
	}
	groups := make(map[string][]Slot, len(e.slots))
	for _, sl := range e.slots {
		groups[sl.Before] = append(groups[sl.Before], sl)
	}
	return groups
}

func (e *Editor) emitSlotsBefore(groups map[string][]Slot, before string, y *float32, z float32) {
	if len(groups) == 0 {
		return
	}
	list := groups[before]
	if len(list) == 0 {
		return
	}
	for _, sl := range list {
		h := sl.Height * z
		e.laidSlots = append(e.laidSlots, laidSlot{
			key:          sl.Key,
			before:       before,
			baseH:        sl.Height,
			y:            *y,
			h:            h,
			beforeHandle: len(e.handles),
			afterHandle:  len(e.handles) - 1,
			rowStart:     len(e.rows),
			decStart:     len(e.decorations),
			resStart:     len(e.resizers),
			foldStart:    len(e.foldButtons),
			outStart:     len(e.outline),
		})
		*y += h
	}
}

func (e *Editor) recordLaidSlotSpec(o Options) {
	e.laidSlotsDisabled = e.slotsDisabled(o)
	if e.laidSlotsDisabled || len(e.slots) == 0 {
		e.laidSlotSpec = e.laidSlotSpec[:0]
		return
	}
	if cap(e.laidSlotSpec) < len(e.slots) {
		e.laidSlotSpec = make([]slotSpec, len(e.slots))
	} else {
		e.laidSlotSpec = e.laidSlotSpec[:len(e.slots)]
	}
	for i, sl := range e.slots {
		e.laidSlotSpec[i] = slotSpec{key: sl.Key, before: sl.Before, height: sl.Height}
	}
}

func (e *Editor) indexedSlot(i int) *laidSlot {
	s := &e.laidSlots[i]
	if e.hasLazyY {
		if off := e.slotYOff.query64(i); off != s.yApplied {
			s.y += float32(off - s.yApplied)
			s.yApplied = off
		}
	}
	return s
}

// firstBodyTop returns the top Y of the first top-level block or leading slot.
func (e *Editor) firstBodyTop() float32 {
	top := e.contentEnd
	if len(e.handles) > 0 {
		top = e.indexedHandle(0).top
	}
	if len(e.laidSlots) > 0 && e.laidSlots[0].beforeHandle == 0 {
		if sy := e.indexedSlot(0).y; sy < top {
			top = sy
		}
	}
	return top
}

// handleBottom returns the vertical bottom of top-level handle hi in document
// coordinates, stopping at the first slot that follows hi instead of absorbing
// slot height into the preceding block.
func (e *Editor) handleBottom(hi int) float32 {
	if len(e.laidSlots) > 0 {
		si := sort.Search(len(e.laidSlots), func(k int) bool {
			return e.laidSlots[k].beforeHandle > hi
		})
		if si < len(e.laidSlots) && e.laidSlots[si].beforeHandle == hi+1 {
			return e.indexedSlot(si).y
		}
	}
	if hi+1 < len(e.handles) {
		return e.indexedHandle(hi + 1).top
	}
	return e.contentEnd
}

// relayoutSlots updates laid-out geometry in place when only slot heights
// changed, avoiding full text reshaping and keeping content steady when slots
// above the viewport grow or shrink.
func (e *Editor) relayoutSlots(o Options) bool {
	if len(e.laidSlots) == 0 {
		e.recordLaidSlotSpec(o)
		return true
	}
	z := e.zoomFactor()
	type slotDelta struct {
		idx       int
		newBaseH  float32
		newH      float32
		dy        float32
		oldBottom float32
	}
	var deltas []slotDelta
	for _, sl := range e.slots {
		si, ok := e.slotIDs[sl.Key]
		if !ok || si < 0 || si >= len(e.laidSlots) {
			continue
		}
		s := e.indexedSlot(si)
		newH := sl.Height * z
		dy := newH - s.h
		if dy == 0 {
			s.baseH = sl.Height
			continue
		}
		deltas = append(deltas, slotDelta{
			idx:       si,
			newBaseH:  sl.Height,
			newH:      newH,
			dy:        dy,
			oldBottom: s.y + s.h,
		})
	}
	if len(deltas) == 0 {
		e.recordLaidSlotSpec(o)
		return true
	}
	// Apply deltas in laid-out document order.
	sort.Slice(deltas, func(a, b int) bool { return deltas[a].idx < deltas[b].idx })

	origScrollY := e.Scroll.Y()
	var scrollDelta float32
	for _, d := range deltas {
		s := e.indexedSlot(d.idx)
		s.baseH = d.newBaseH
		s.h = d.newH
		dy := d.dy
		if e.hasLazyY {
			e.rowYOff.addRange(s.rowStart, dy)
			e.rowSpace.shiftSuffix(s.rowStart, dy)
			e.decYOff.addRange(s.decStart, dy)
			e.decorationSpace.shiftSuffix(s.decStart, dy)
			e.handleYOff.addRange(s.beforeHandle, dy)
			e.foldYOff.addRange(s.foldStart, dy)
			e.resizerYOff.addRange(s.resStart, dy)
			e.outlineYOff.addRange(s.outStart, dy)
			e.slotYOff.addRange(d.idx+1, dy)
		} else {
			for j := s.rowStart; j < len(e.rows); j++ {
				r := e.indexedRow(j)
				r.rect.Y += dy
				r.y += dy
				if f := r.picture; f != nil {
					f.bounds.Y += dy
					for k := range f.actions {
						f.actions[k].bounds.Y += dy
					}
				}
			}
			e.rowSpace.refitSuffix(s.rowStart)
			for j := s.decStart; j < len(e.decorations); j++ {
				dc := e.indexedDecoration(j)
				dc.rect.Y += dy
				if dc.table.H > 0 {
					dc.table.Y += dy
				}
				for k := range dc.rows {
					dc.rows[k] += dy
				}
			}
			e.decorationSpace.refitSuffix(s.decStart)
			for j := s.beforeHandle; j < len(e.handles); j++ {
				h := e.indexedHandle(j)
				h.top += dy
				h.rect.Y += dy
			}
			for j := s.resStart; j < len(e.resizers); j++ {
				rs := e.indexedResizer(j)
				rs.y += dy
			}
			for j := s.foldStart; j < len(e.foldButtons); j++ {
				f := e.indexedFold(j)
				f.rect.Y += dy
			}
			for j := s.outStart; j < len(e.outline); j++ {
				item := e.indexedOutline(j)
				item.y += dy
			}
			for k := d.idx + 1; k < len(e.laidSlots); k++ {
				e.laidSlots[k].y += dy
			}
		}
		e.height += dy
		e.contentEnd += dy
		for id, bs := range e.motion.blocks {
			if mhi, ok := e.handleIDs[id]; ok && mhi >= s.beforeHandle {
				bs.laidY += dy
				e.motion.blocks[id] = bs
			}
		}
		if origScrollY > 0 && d.oldBottom <= origScrollY+0.5 {
			scrollDelta += dy
		}
	}
	e.recordLaidSlotSpec(o)
	e.slotLayoutRev++
	if scrollDelta != 0 {
		nextY := max(0, origScrollY+scrollDelta)
		if e.viewport > 0 {
			maxY := max(0, e.scrollContentHeight(o.Footer != nil)-e.viewport)
			nextY = min(nextY, maxY)
		}
		e.reanchorScroll(nextY)
	}
	return true
}

// BlockRect returns the laid-out bounds of blockID in editor content
// coordinates (the same coordinate space as Scroll.Y and BoundsForRange), or
// false when blockID is not present or is currently hidden under a fold.
func (e *Editor) BlockRect(blockID string) (ui.Rect, bool) {
	if e == nil || blockID == "" {
		return ui.Rect{}, false
	}
	if hi, ok := e.handleIDs[blockID]; ok {
		top := e.indexedHandle(hi).top
		bottom := e.handleBottom(hi)
		bx, bw := e.padding, e.bodyWidth()
		if d, hasTable := e.tableDecoration(blockID); hasTable {
			bx = min(bx, d.rect.X)
			bw = max(bw, d.rect.W)
		}
		return ui.Rect{X: bx, Y: top, W: bw, H: max(0, bottom-top)}, true
	}
	if di, ok := e.decorationIDs[blockID]; ok {
		return e.indexedDecoration(di).rect, true
	}
	if ri, ok := e.rowIDs[blockID]; ok {
		return e.indexedRow(ri).rect, true
	}
	return ui.Rect{}, false
}

// SlotRect returns the laid-out bounds of the slot with key in editor content
// coordinates, or false when no laid-out slot has that key.
func (e *Editor) SlotRect(key string) (ui.Rect, bool) {
	if e == nil || key == "" {
		return ui.Rect{}, false
	}
	si, ok := e.slotIDs[key]
	if !ok || si < 0 || si >= len(e.laidSlots) {
		return ui.Rect{}, false
	}
	s := e.indexedSlot(si)
	return ui.Rect{X: e.padding, Y: s.y, W: e.bodyWidth(), H: s.h}, true
}

func (e *Editor) runPendingScroll() {
	if p := e.pendingScroll; !p.empty() {
		e.pendingScroll = Place{}
		e.jumpToPlace(p)
	}
}

// mountSlotControls mounts host-provided native controls inside visible body
// slots (plus any offscreen slot that currently holds keyboard focus). Passing
// only stable slot keys to ui.For ensures height, position, zoom, and sibling
// changes update wrapper geometry reactively without rebuilding child controls.
func (e *Editor) mountSlotControls(layoutUpdate *ui.Signal[uint64]) {
	focusedKey := ui.NewSignal("")
	scrollBucket := ui.NewMemo(func() int {
		vp := e.viewport
		if vp <= 0 {
			vp = 900
		}
		step := max(float32(200), vp*0.25)
		return int(e.Scroll.Y() / step)
	})
	mountedKeys := ui.NewMemoFunc(func() []string {
		layoutUpdate.Get()
		focusKey := focusedKey.Get()
		if e.printing || e.staticPreview || len(e.laidSlots) == 0 || len(e.slotBuilds) == 0 {
			return nil
		}
		_ = scrollBucket.Get()
		return ui.Untrack(func() []string {
			vp := e.viewport
			if vp <= 0 {
				vp = 900
			}
			overscan := max(float32(300), vp*0.6)
			winTop := e.Scroll.Y() - overscan
			winBot := e.Scroll.Y() + vp + overscan

			// Slots are non-overlapping in ascending Y order, so y+h is
			// monotonic and binary search finds the first potentially visible slot.
			start := sort.Search(len(e.laidSlots), func(i int) bool {
				sl := e.indexedSlot(i)
				return sl.y+sl.h >= winTop
			})
			end := start
			for end < len(e.laidSlots) {
				sl := e.indexedSlot(end)
				if sl.y > winBot {
					break
				}
				end++
			}

			focusIdx := -1
			if focusKey != "" {
				if si, ok := e.slotIDs[focusKey]; ok && si >= 0 && si < len(e.laidSlots) && e.slotBuilds[focusKey] != nil {
					focusIdx = si
				}
			}

			keys := make([]string, 0, max(0, end-start)+1)
			if focusIdx >= 0 && focusIdx < start {
				keys = append(keys, e.laidSlots[focusIdx].key)
			}
			for i := start; i < end; i++ {
				k := e.laidSlots[i].key
				if e.slotBuilds[k] != nil {
					keys = append(keys, k)
				}
			}
			if focusIdx >= end {
				keys = append(keys, e.laidSlots[focusIdx].key)
			}
			return keys
		})
	}, slices.Equal)

	ui.For(mountedKeys, func(key string) string { return key }, func(key string) {
		build := e.slotBuilds[key]
		if build == nil {
			return
		}
		geom := func() ui.Rect {
			layoutUpdate.Get()
			if rc, ok := e.SlotRect(key); ok {
				return rc
			}
			return ui.Rect{}
		}
		box := ui.Column().Key("slot:"+key).Style(
			mygostyle.Position(mygostyle.Absolute),
			mygostyle.Left(func() float32 { return geom().X }),
			mygostyle.Top(func() float32 { return geom().Y }),
			mygostyle.Width(func() float32 { return geom().W }),
		)
		if e.slotFits(key) {
			e.fitSlot(key, box)
		} else {
			box.Style(mygostyle.Height(func() float32 { return geom().H }))
		}
		ui.Watch(box.FocusWithin, func(within, _ bool) {
			if within {
				focusedKey.Set(key)
			} else if focusedKey.Peek() == key {
				focusedKey.Set("")
			}
		})
		ui.OnCleanup(func() {
			if focusedKey.Peek() == key {
				focusedKey.Set("")
			}
		})
		box.Children(build)
	})
}
