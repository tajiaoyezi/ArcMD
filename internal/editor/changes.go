package editor

import (
	"slices"

	"github.com/Ciao1019/ArcMD/internal/document"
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

type changeIndex struct {
	spansByBlock map[string][]ChangeSpan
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
	var byBlock map[string][]ChangeSpan
	if len(e.changes.Spans) > 0 {
		byBlock = make(map[string][]ChangeSpan, len(e.changes.Spans))
		for _, sp := range e.changes.Spans {
			if sp.BlockID == "" || sp.End <= sp.Start {
				continue
			}
			byBlock[sp.BlockID] = append(byBlock[sp.BlockID], sp)
		}
	}
	e.changeIdx = changeIndex{
		spansByBlock: byBlock,
	}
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
	rad := 4 * z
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
			if box.W > 0 {
				p.Fill(box, fill, rad)
			}
		}
	}
}

// drawRowForeground paints row r's foreground glyphs, recoloring any inline
// ChangeRemoved spans to Page.Changes.RemovedText without reshaping the layout.
func (e *Editor) drawRowForeground(p *ui.Painter, r row, x, y float32, ink mygostyle.Color, progress float32) {
	if !e.hasChanges || progress <= 0 || r.layout == nil || r.leaf.Block == nil {
		r.layout.TextLayout.DrawForeground(p, x, y, ink)
		return
	}
	spans := e.changeSpansForBlock(r.leaf.Block.ID)
	if len(spans) == 0 {
		r.layout.TextLayout.DrawForeground(p, x, y, ink)
		return
	}
	leafLen := document.Len(r.leaf.Block.Text())
	var removed []ui.TextInputRange
	for _, sp := range spans {
		if sp.Kind != ChangeRemoved {
			continue
		}
		s0, s1, ok := clampChangeRange(sp.Start, sp.End, leafLen)
		if !ok {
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
// strikethrough lines for removed spans and dotted underlines for format-only
// spans.
func (e *Editor) paintRowChangeSpansForeground(p *ui.Painter, bounds ui.Rect, r row, dx, dy, scrollX, scrollY float32, t *ui.Theme, progress float32) {
	if !e.hasChanges || progress <= 0 || r.layout == nil || r.leaf.Block == nil {
		return
	}
	spans := e.changeSpansForBlock(r.leaf.Block.ID)
	if len(spans) == 0 {
		return
	}
	z := e.zoomFactor()
	baseX := bounds.X + r.x + dx - scrollX
	baseY := bounds.Y + r.y + dy - scrollY
	strikeCol := scaleColorAlpha(e.page.Changes.RemovedText, 0.85*progress)
	strikeH := max(float32(1), 1.2*z)
	formatCol := scaleColorAlpha(e.changeAccentColor(t), progress)
	dotR := max(float32(0.75), 0.95*z)
	dotStep := max(float32(3), 5.0*z)

	for _, sp := range spans {
		switch sp.Kind {
		case ChangeRemoved:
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
