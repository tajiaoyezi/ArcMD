package editor

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// MyGo exposes the window's size but no live-resize begin/end state. A short
// quiet period coalesces native resize events, including frames between them.
// Schedule the final exact layout even if the user releases without more input.
const windowResizeQuiet = 120 * time.Millisecond

// Finishing a long document in one frame blocks new resize events for over
// 100 ms. Bound offscreen work per frame; visible text is never budgeted.
const resizeBatchShapes = 32

type windowResize struct {
	width   float32
	until   time.Time
	pending bool
	batchAt time.Time
}

func (e *Editor) layoutForView(o Options) {
	if e.windowResize.pending && e.resizePending && !o.Resizing {
		o.Resizing = true
		now := e.services.Now()
		// Layout, viewport and scroll measurements may all be published
		// during a frame. They share one budget for offscreen shaping.
		if now != e.windowResize.batchAt {
			e.windowResize.batchAt = now
			e.resizeBatch = true
			e.resizeRemaining = resizeBatchShapes
		}
	}
	batch := e.resizeBatch
	e.layout(o)
	e.awaitBoards()
	e.resizeBatch, e.resizeRemaining = false, 0
	// Reflow above the reading anchor changes its absolute scroll offset.
	// Refresh the viewport at that new offset before painting, without doing
	// any more offscreen work. The latest width always wins if input resumes.
	if o.Resizing && e.resizePending && e.resizeScroll != e.Scroll.Y() {
		e.layout(o)
	}
	e.materializeViewport(o)
	if !e.resizePending {
		e.windowResize.pending = false
	} else if batch {
		e.updateAfter(8 * time.Millisecond)
	}
}

func (r *windowResize) active(update func(time.Duration)) bool {
	c := ui.Current()

	width := c.Size().Get().Width
	now := c.Now()
	if r.width > 0 && width != r.width {
		r.until = now.Add(windowResizeQuiet)
	}
	r.width = width
	if now.Before(r.until) {
		update(r.until.Sub(now))
		return true
	}
	return false
}

// While a host resizes the viewport, retain the cached shaping of paragraphs
// well outside it. Visible paragraphs still wrap at the exact current width.
// Native window resizing finishes in bounded batches after release; explicit
// host resizes finish at once. Both preserve the reading anchor.
func (e *Editor) deferResizeShape(o Options, y, height float32) bool {
	if !o.Resizing || e.viewport <= 0 {
		return false
	}
	overscan := e.viewport / 2
	offscreen := y+height < e.Scroll.Y()-overscan || y > e.Scroll.Y()+e.viewport+overscan
	if offscreen && e.resizeBatch && e.resizeRemaining > 0 {
		e.resizeRemaining--
		return false
	}
	return offscreen
}

type resizeAnchor struct {
	id     string
	offset float32
}

func (e *Editor) resizeAnchor() resizeAnchor {
	if e.Scroll.Y() <= 0 {
		return resizeAnchor{}
	}
	for i := range e.rowSpace.between(e.Scroll.Y()+0.01, max(e.Scroll.Y()+1, e.height+1000)) {
		r := e.indexedRow(i)
		if r.rect.Y+r.rect.H > e.Scroll.Y() {
			return resizeAnchor{r.leaf.Block.ID, e.Scroll.Y() - r.rect.Y}
		}
	}
	return resizeAnchor{}
}

func (e *Editor) materializeAnchor() resizeAnchor {
	if e.Scroll.Y() <= 0 {
		return resizeAnchor{}
	}
	y := e.Scroll.Y()
	vp := e.viewport
	if vp <= 0 {
		vp = 900
	}
	var fallback resizeAnchor
	for i := range e.rowSpace.between(y+0.01, max(y+1, y+vp)) {
		r := e.indexedRow(i)
		if r.rect.Y+r.rect.H <= y {
			continue
		}
		if fallback.id == "" {
			fallback = resizeAnchor{r.leaf.Block.ID, y - r.rect.Y}
		}
		if r.layout != nil {
			return resizeAnchor{r.leaf.Block.ID, y - r.rect.Y}
		}
	}
	if fallback.id != "" {
		return fallback
	}
	return e.resizeAnchor()
}

// reanchorScroll moves the page to nextY because its content moved, carrying
// any scroll in progress along so that it still ends at the same content.
func (e *Editor) reanchorScroll(nextY float32) {
	dy := nextY - e.Scroll.Y()
	if abs32(dy) <= 0.01 {
		return
	}
	if scroller := e.Scroll.drawingIn; scroller.Valid() {
		// The container is already laid out. Correct it now so the next
		// wheel delta adds to the anchor before the next frame.
		scroller.ScrollTo(e.Scroll.X(), nextY)
		e.Scroll.paintY = nextY
		if e.scrollGlide.active {
			e.scrollGlide.to = max(0, e.scrollGlide.to+dy)
			e.scrollGlide.lastY = max(0, e.scrollGlide.lastY+dy)
			e.scrollGlide.pending = max(0, e.scrollGlide.pending+dy)
		}
	} else {
		e.Scroll.SetY(nextY)
		if e.scrollGlide.active {
			e.scrollGlide.to = max(0, e.scrollGlide.to+dy)
			e.scrollGlide.pending = nextY
		}
	}
	if e.outlineState.jump.active() {
		e.outlineState.jump.from = max(0, e.outlineState.jump.from+dy)
		e.outlineState.jump.to = max(0, e.outlineState.jump.to+dy)
		e.outlineState.jump.last = max(0, e.outlineState.jump.last+dy)
	}
}

func (e *Editor) restoreResizeAnchor(anchor resizeAnchor) {
	if anchor.id == "" {
		return
	}
	apply := func(r *row) {
		e.reanchorScroll(max(0, r.rect.Y+min(anchor.offset, max(0, r.rect.H-1))))
	}
	if idx, ok := e.rowIDs[anchor.id]; ok {
		apply(e.indexedRow(idx))
		return
	}
	for i := range e.rows {
		r := e.indexedRow(i)
		if r.leaf.Block.ID == anchor.id {
			apply(r)
			return
		}
	}
}
