package editor

import (
	"slices"
	"strconv"
	"time"

	"github.com/Ciao1019/ArcMD/internal/textlayout"
	"github.com/egoist/mygo/ui"
)

// A page that compares two versions needs more than marks: places, which are
// what a reader steps through, one bar beside a whole place, notes about
// formatting, and pages measured before they are shown.

// Place is a stretch of the page: top-level blocks and slots that follow each
// other, such as everything one change touches.
type Place struct {
	Blocks []string // block IDs
	Slots  []string // slot keys
	Stop   int      // which of its PlaceStops to go to; past them is the last
}

func (p Place) empty() bool { return len(p.Blocks) == 0 && len(p.Slots) == 0 }

func (p Place) equal(q Place) bool {
	return slices.Equal(p.Blocks, q.Blocks) && slices.Equal(p.Slots, q.Slots)
}

// owner is the ID whose delay a place's own marks follow.
func (p Place) owner() string {
	if len(p.Blocks) > 0 {
		return p.Blocks[0]
	}
	if len(p.Slots) > 0 {
		return p.Slots[0]
	}
	return ""
}

// PlaceBar draws one bar in the left margin beside a whole Place.
type PlaceBar struct {
	Place Place
	Bar   ChangeBar
}

func (b PlaceBar) equal(o PlaceBar) bool { return b.Bar == o.Bar && b.Place.equal(o.Place) }

// markReveal is how long a mark takes to draw itself in.
const markReveal = 340 * time.Millisecond

// beginChangePaint returns the progress every mark shares, and keeps the page
// painting while some mark is still drawing itself in.
func (e *Editor) beginChangePaint(p *ui.Painter) float32 {
	if e.hasChanges && !e.changes.Since.IsZero() && !e.printing {
		e.changeNow = p.Now()
		last := time.Duration(0)
		for _, d := range e.changes.Delays {
			last = max(last, d)
		}
		if !e.reduceMotion && e.changeNow.Sub(e.changes.Since) < last+markReveal {
			p.AnimationFrame()
		}
	}
	return e.changes.revealProgress()
}

// markProgress is how far the marks of owner, a top-level block, have drawn
// themselves in, out of progress.
func (e *Editor) markProgress(owner string, progress float32) float32 {
	if !e.hasChanges || e.changes.Since.IsZero() || e.printing || e.reduceMotion {
		return progress
	}
	t := float32(e.changeNow.Sub(e.changes.Since)-e.changes.Delays[owner]) / float32(markReveal)
	t = 1 - min(1, max(0, t))
	return progress * (1 - t*t*t)
}

// codeLineLabel is the number shown beside a line of a code block: its place
// in the block, unless the host numbers that block itself.
func (e *Editor) codeLineLabel(id string, line int) string {
	own, ok := e.changes.CodeNumbers[id]
	if !ok {
		return strconv.Itoa(line + 1)
	}
	if line >= len(own) || own[line] <= 0 {
		return ""
	}
	return strconv.Itoa(own[line])
}

// rowNote is a note about the formatting of a row and where it stands, from
// the row's x and y.
type rowNote struct {
	layout *textlayout.TextLayout
	rect   ui.Rect
}

// layoutChangeNote places the note about r after its last line, or on lines of
// its own when it does not fit, and returns the height that adds.
func (e *Editor) layoutChangeNote(r row, width float32) float32 {
	note := e.changes.Notes[r.leaf.Block.ID]
	if note == "" || literalBlock(r.leaf.Block.Kind) {
		return 0
	}
	z := e.zoomFactor()
	font := textlayout.Font{Family: "system-ui", Size: 11.5 * z}
	n := rowNote{layout: e.cachedTextLayout(note, font)}
	w, lineH := n.layout.Size()
	w += 14 * z
	h := 20 * z
	var last ui.Rect
	if lines := r.layout.Lines(); len(lines) > 0 {
		last = lines[len(lines)-1].Rect
	}
	x := last.X
	if last.W > 0 {
		x += last.W + 12*z
	}
	more := float32(0)
	if x+w <= width {
		n.rect = ui.Rect{X: x, Y: last.Y + (last.H-h)/2, W: w, H: h}
	} else {
		if w > width { // as in a narrow column of a table
			n.layout = textlayout.ShapeText(note, font.Style(), max(24*z, width-14*z))
			textW, textH := n.layout.Size()
			w, h = textW+14*z, h+textH-lineH
		}
		_, textH := r.layout.Size()
		n.rect = ui.Rect{Y: textH + 4*z, W: w, H: h}
		more = 4*z + h
	}
	if e.rowNotes == nil {
		e.rowNotes = map[string]rowNote{}
	}
	e.rowNotes[r.leaf.Block.ID] = n
	return more
}

func (e *Editor) paintChangeNote(p *ui.Painter, bounds ui.Rect, r row, dx, dy float32, t *ui.Theme, progress float32) {
	note, ok := e.rowNotes[r.leaf.Block.ID]
	if !ok {
		return
	}
	progress = e.markProgress(r.leaf.Owner, progress)
	if progress <= 0 {
		return
	}
	z := e.zoomFactor()
	accent := e.changeAccentColor(t)
	box := note.rect
	box.X += bounds.X + r.x + dx
	box.Y += bounds.Y + r.y + dy
	p.Fill(box, scaleColorAlpha(accent, .11*progress), 6*z)
	_, h := note.layout.Size()
	note.layout.Draw(p, box.X+7*z, box.Y+(box.H-h)/2, scaleColorAlpha(accent, progress))
}

// blockBand is where the content of a top-level block starts and ends,
// without the room around it.
func (e *Editor) blockBand(id string) (top, bottom float32, ok bool) {
	if i, found := e.decorationIDs[id]; found {
		r := e.indexedDecoration(i).rect
		return r.Y, r.Y + r.H, true
	}
	if i, found := e.rowIDs[id]; found {
		r := *e.indexedRow(i)
		band := e.changeBlockVisualRect(r)
		if note, ok := e.rowNotes[id]; ok {
			band.H = max(band.H, r.y+note.rect.Y+note.rect.H-band.Y)
		}
		return band.Y, band.Y + band.H, true
	}
	if r, found := e.BlockRect(id); found {
		return r.Y, r.Y + max(0, r.H-8*e.zoomFactor()), true
	}
	return 0, 0, false
}

// placeBand is where the content of p starts and ends on the page.
func (e *Editor) placeBand(p Place) (top, bottom float32, ok bool) {
	add := func(y0, y1 float32) {
		if !ok {
			top, bottom, ok = y0, y1, true
			return
		}
		top, bottom = min(top, y0), max(bottom, y1)
	}
	for _, id := range p.Blocks {
		if y0, y1, found := e.blockBand(id); found {
			add(y0, y1)
		}
	}
	z := e.zoomFactor()
	for _, key := range p.Slots {
		i, found := e.slotIDs[key]
		if !found || i >= len(e.laidSlots) {
			continue
		}
		s := e.indexedSlot(i)
		lead, tail := float32(0), float32(0)
		for _, sl := range e.slots {
			if sl.Key == key {
				lead, tail = sl.Lead, sl.Tail
				if !sl.Fit {
					lead, tail = lead*z, tail*z
				}
				break
			}
		}
		add(s.y+lead, max(s.y+lead, s.y+s.h-tail))
	}
	return top, bottom, ok
}

func (e *Editor) paintPlaceBars(p *ui.Painter, bounds ui.Rect, top, bottom float32, t *ui.Theme, progress float32) {
	z := e.zoomFactor()
	for _, b := range e.changes.Bars {
		y0, y1, ok := e.placeBand(b.Place)
		if !ok || y1 < top || y0 > bottom {
			continue
		}
		progress := e.markProgress(b.Place.owner(), progress)
		color, ok := e.changeBarColor(b.Bar, t, progress)
		if !ok {
			continue
		}
		x := e.padding - 15*z
		dy := float32(0)
		for i, id := range b.Place.Blocks {
			if i == 0 {
				dy = e.ownerVisualDY(id)
			}
			if d, found := e.tableDecoration(id); found {
				x = min(x, d.rect.X-11*z)
			}
		}
		p.Fill(ui.Rect{X: bounds.X + x, Y: bounds.Y + y0 + dy, W: 3 * z, H: max(3*z, (y1-y0)*progress)}, color, 1.5*z)
	}
}

// PlaceView returns where p stands in the visible part of the page: its top,
// its height, and the height of the visible part.
func (e *Editor) PlaceView(p Place) (top, height, viewport float32, ok bool) {
	y0, y1, ok := e.placeBand(p)
	if !ok {
		return 0, 0, 0, false
	}
	return y0 - e.Scroll.Y(), y1 - y0, e.viewport, true
}

// PlaceScroll is the scroll position GlideToPlace goes to: it shows p about a
// quarter down the page, higher when p is tall, and a change in it when p is
// taller than the view.
func (e *Editor) PlaceScroll(p Place) (float32, bool) {
	stop, ok := e.stopOf(p)
	return stop.scroll, ok
}

func (e *Editor) stopOf(p Place) (placeStop, bool) {
	stops := e.placeStops(p)
	if len(stops) == 0 {
		return placeStop{}, false
	}
	return stops[min(max(0, p.Stop), len(stops)-1)], true
}

// GlideToPlace scrolls smoothly until p shows, and unfolds what hides it.
func (e *Editor) GlideToPlace(p Place) {
	if p.empty() {
		return
	}
	ids := slices.Clone(p.Blocks)
	for _, sl := range e.slots {
		if slices.Contains(p.Slots, sl.Key) {
			ids = append(ids, sl.Before)
		}
	}
	for _, id := range ids {
		if id != "" && e.Engine.Reveal(id) {
			e.unfoldPending, e.ready = true, false
			e.sync()
		}
	}
	e.pendingScroll = p
	e.invalidate()
}

func (e *Editor) jumpToPlace(p Place) {
	stop, ok := e.stopOf(p)
	if !ok {
		return
	}
	if i, found := e.rowIDs[stop.code]; found {
		_, _, view, all, _, _ := e.codeVScrollFor(*e.indexedRow(i))
		setScrollY(&e.codeScrollY, stop.code, stop.inner, all-view)
	}
	c, to := ui.Current(), stop.scroll
	e.scrollGlide.active = false
	if c.Preferences().ReduceMotion {
		e.Scroll.SetY(to)
		return
	}
	e.outlineState.jump = outlineJump{place: p, from: e.Scroll.Y(), to: to, last: e.Scroll.Y(), start: c.Now()}
	e.startScrollLoop()
}

// FlashPlace lights p up for a moment, as a bookmark jumped to is lit.
func (e *Editor) FlashPlace(p Place) {
	e.bookmarks.flash, e.bookmarks.flashPlace, e.bookmarks.flashAt = "", p, time.Time{}
	e.invalidate()
}

// placeFlashRect is the band of the page FlashPlace lights.
func (e *Editor) placeFlashRect(p Place) (ui.Rect, bool) {
	y0, y1, ok := e.placeBand(p)
	return ui.Rect{X: e.padding - 8, Y: y0 - 4, W: e.bodyWidth() + 16, H: y1 - y0 + 8}, ok
}

// ContentHeight lays the page out at width, without showing it, and returns
// the height that shows all of it.
func (e *Editor) ContentHeight(o Options, width float32) float32 {
	o.Width = width
	e.loadWhiteboard = o.LoadWhiteboard
	e.loadPDF = o.LoadPDF
	e.loadNoteSection = o.LoadNoteSection
	e.loadBook = o.LoadBook
	e.loadDatabase = o.LoadDatabase
	e.databaseSnapshot = o.DatabaseSnapshot
	e.codeNoWrap, e.codeMaxHeight, e.imageMaxHeight = o.CodeNoWrap, o.CodeMaxHeight, o.ImageMaxHeight
	e.setChanges(o.Changes)
	e.page = pageOf(o.Page, o.Theme)
	e.layout(o)
	return e.scrollContentHeight(o.Footer != nil)
}

func (e *Editor) slotFits(key string) bool {
	return slices.ContainsFunc(e.slots, func(s Slot) bool { return s.Key == key && s.Fit })
}

// fitSlot makes the slot as high as box, which holds its content.
func (e *Editor) fitSlot(key string, box ui.Element) {
	ui.Watch(box.Size().Get, func(size, _ ui.Size) {
		if size.Width <= 0 {
			return // it is not laid out yet
		}
		if fit, ok := e.slotFit[key]; ok && abs32(size.Height-fit) < .25 {
			return
		}
		if e.slotFit == nil {
			e.slotFit = make(map[string]float32)
		}
		e.slotFit[key] = size.Height
		e.updateAfter(0)
	})
}
