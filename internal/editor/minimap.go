package editor

import (
	"math"
	"strings"

	"github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The minimap is a narrow overview of the whole document at the editor's
// right edge, as CodeGlance draws one in an IDE. It is built from the block
// geometry the layout already keeps, so it costs nothing to shape; a fixed
// row profile keeps painting independent of the document's length.
const (
	minimapWidth     = 64
	minimapMinPage   = 560 // narrowest page left after the strip takes its room
	minimapPadX      = 10
	minimapPadY      = 12
	minimapStripPadY = 4
	minimapRows      = 600
	minimapMinThumb  = 24
)

// minimapTone is what a profile row looks like: text lines, a filled block
// (code, table, image), a heading, or a rule. The order is the priority used
// when several blocks share a row.
type minimapTone uint8

const (
	minimapToneNone minimapTone = iota
	minimapToneRule
	minimapToneText
	minimapToneFill
	minimapToneHeading
)

type minimapRow struct {
	tone   minimapTone
	x0, x1 float32 // fractions of the track's width
}

type minimapProfile struct {
	rows [minimapRows]minimapRow
}

// minimapKey identifies the geometry a profile was built from. Document
// revision alone is not enough: materializing offscreen rows can change
// heights without a revision, and width changes re-wrap the text.
type minimapKey struct {
	doc        *document.Document
	revision   uint64
	width      float32
	height     float32
	contentEnd float32
	totalH     float32
	handles    int
	lazy       bool
	slotRev    uint64
}

type minimapState struct {
	room     float32
	dragging bool
	grabFrac float32
	key      minimapKey
	profile  minimapProfile
	valid    bool
	builds   uint64 // test/diagnostic counter
}

func minimapTextBlockEmpty(b *document.Block) bool {
	if len(b.Children) > 0 {
		return false
	}
	for _, r := range b.Runs {
		if r.IsImage() || strings.TrimSpace(r.Text) != "" {
			return false
		}
	}
	return true
}

// minimapStyle maps a top-level block to its bar shape and tone. Unknown
// kinds are filled blocks: new embeds read as structure rather than text.
func minimapStyle(b *document.Block) (x0, x1 float32, tone minimapTone) {
	if b == nil {
		return 0, 1, minimapToneText
	}
	switch b.Kind {
	case "heading":
		if minimapTextBlockEmpty(b) {
			return 0, 0, minimapToneNone
		}
		return 0, .92, minimapToneHeading
	case "paragraph", "toggle":
		if minimapTextBlockEmpty(b) {
			return 0, 0, minimapToneNone
		}
		return 0, 1, minimapToneText
	case "bullet", "numbered", "task":
		if minimapTextBlockEmpty(b) {
			return 0, 0, minimapToneNone
		}
		return .08, 1, minimapToneText
	case "quote":
		if minimapTextBlockEmpty(b) {
			return 0, 0, minimapToneNone
		}
		return .04, .96, minimapToneText
	case "callout", "blockquote":
		return .04, .96, minimapToneText
	case "rule":
		return 0, 1, minimapToneRule
	default:
		return 0, 1, minimapToneFill
	}
}

func (t minimapTone) alpha() float32 {
	switch t {
	case minimapToneHeading:
		return .55
	case minimapToneFill:
		return .20
	case minimapToneText:
		return .13
	case minimapToneRule:
		return .30
	}
	return 0
}

func (t minimapTone) height() float32 {
	switch t {
	case minimapToneHeading:
		return 1
	case minimapToneFill:
		return .8
	case minimapToneText:
		return .55
	case minimapToneRule:
		return .35
	}
	return 0
}

// minimapReserve returns the room the strip takes, 0 when it is off or the
// page left beside it is too narrow. It runs after the outline's reserve.
func (e *Editor) minimapReserve(o Options) float32 {
	want := o.Minimap && !e.printing && !e.noteSectionChild &&
		o.Width-minimapWidth >= minimapMinPage
	// A floating outline on the right is an overlay over the same edge: it
	// would cover the strip, so the strip steps aside until it is dismissed.
	if e.outlineState.right && e.outlineState.mode == outlineFloating && e.outlineState.floating {
		want = false
	}
	if !want {
		e.minimap.dragging = false
		e.minimap.room = 0
		return 0
	}
	e.minimap.room = minimapWidth
	return minimapWidth
}

// minimapTotalHeight is the vertical span represented by the minimap track.
// Sharing the scroll container's full height keeps block positions aligned
// with the viewport thumb in short documents, footers, and typewriter mode.
func (e *Editor) minimapTotalHeight() float32 {
	return max(float32(1), max(e.contentEnd, e.outlineState.scrollMax+e.viewport))
}

// minimapProfile builds or reuses the normalized row profile from block
// geometry. It reads through indexedHandle so lazy Y offsets apply.
func (e *Editor) minimapProfile() *minimapProfile {
	s := &e.minimap
	totalH := e.minimapTotalHeight()
	key := minimapKey{
		doc:        e.Doc,
		revision:   e.Revision(),
		width:      e.width,
		height:     e.height,
		contentEnd: e.contentEnd,
		totalH:     totalH,
		handles:    len(e.handles),
		lazy:       e.hasLazyY,
		slotRev:    e.slotLayoutRev,
	}
	if s.valid && s.key == key {
		return &s.profile
	}
	s.key, s.valid = key, true
	s.builds++
	s.profile = minimapProfile{}
	if len(e.handles) == 0 || e.contentEnd <= 0 {
		return &s.profile
	}
	docH := totalH
	for i := range e.handles {
		h := e.indexedHandle(i)
		if h.index < 0 || h.index >= len(e.Doc.Blocks) {
			continue
		}
		x0, x1, tone := minimapStyle(e.Doc.Blocks[h.index])
		if tone == minimapToneNone {
			continue
		}
		top := h.top
		bottom := e.handleBottom(i)
		if bottom <= top {
			bottom = top + 1
		}
		a := min(max(int(float64(top)/float64(docH)*minimapRows), 0), minimapRows-1)
		b := min(max(int(math.Ceil(float64(bottom)/float64(docH)*minimapRows)), a+1), minimapRows)
		for j := a; j < b; j++ {
			if tone >= s.profile.rows[j].tone {
				s.profile.rows[j] = minimapRow{tone: tone, x0: x0, x1: x1}
			}
		}
	}
	return &s.profile
}

// minimapTop is where the track starts. A collapsed right outline keeps its
// expand button at the top of the same edge, so the track starts below it.
func (e *Editor) minimapTop() float32 {
	top := float32(minimapPadY)
	s := &e.outlineState
	if s.right && ((s.mode == outlineBeside && !s.open) || (s.mode == outlineFloating && !s.floating)) {
		top = max(top, s.buttonTop+36)
	}
	return top
}

// minimapGeometry returns the track and viewport thumb in the strip's local
// coordinates.
func (e *Editor) minimapGeometry() (track, thumb ui.Rect) {
	top := e.minimapTop()
	track = ui.Rect{
		X: minimapPadX,
		Y: minimapStripPadY,
		W: e.minimap.room - 2*minimapPadX,
		H: e.viewport - top - minimapPadY,
	}
	if track.W <= 0 || track.H <= 0 {
		return ui.Rect{}, ui.Rect{}
	}
	maxScroll := e.outlineState.scrollMax
	contentH := max(e.viewport, e.minimapTotalHeight())
	thumbH := track.H
	if maxScroll > 0 && contentH > e.viewport {
		thumbH = min(track.H, max(float32(minimapMinThumb), track.H*e.viewport/contentH))
	}
	y := track.Y
	if maxScroll > 0 {
		y += (track.H - thumbH) * min(max(e.Scroll.Y()/maxScroll, 0), 1)
	}
	return track, ui.Rect{X: track.X, Y: y, W: track.W, H: thumbH}
}

// minimapScrollFor maps a pointer position on the track to a scroll offset.
// top is the thumb's top within the track; grab is where the press landed
// inside it, so a drag keeps that point under the pointer.
func minimapScrollFor(y, trackY, trackH, thumbH, grab, maxScroll float32) float32 {
	if maxScroll <= 0 || trackH <= thumbH {
		return 0
	}
	top := min(max(y-grab, trackY), trackY+trackH-thumbH)
	return maxScroll * (top - trackY) / (trackH - thumbH)
}

// scrollFromMinimap hands the scroll to the strip, canceling any glide or
// outline jump so they do not fight the pointer.
func (e *Editor) scrollFromMinimap(y float32, track ui.Rect, thumbH float32) {
	maxScroll := e.outlineState.scrollMax
	grab := e.minimap.grabFrac * thumbH
	target := min(max(minimapScrollFor(y, track.Y, track.H, thumbH, grab, maxScroll), 0), maxScroll)
	// Taking the pointer cancels an outline jump or a glide even when the
	// target happens to be where the page already is.
	e.scrollGlide.active = false
	e.outlineState.jump = outlineJump{}
	if target == e.Scroll.Y() {
		return
	}
	e.reveal = false
	e.Scroll.SetY(target)
	e.updateAfter(0)
}

// minimapView draws the strip and handles its presses. rightInset is the
// room a right-side outline takes, so the strip sits inside it.
func (e *Editor) minimapView(pane ui.Element, theme *ui.Theme, rightInset float32) {
	c := ui.Current()
	if e.minimap.room <= 0 || e.viewport <= 0 {
		return
	}
	if theme == nil {
		theme = c.Theme()
	}
	// The frame that opens a floating right outline sees the previous
	// frame's reserve; step aside at once rather than under its panel.
	if e.outlineState.right && e.outlineState.mode == outlineFloating && e.outlineState.floating {
		return
	}
	track := ui.Untrack(func() ui.Rect { tr, _ := e.minimapGeometry(); return tr })
	if track.W <= 0 || track.H <= 0 {
		return
	}
	top := e.minimapTop()
	stripTop := max(float32(0), top-minimapStripPadY)
	stripH := track.H + 2*minimapStripPadY
	strip := ui.Box().Key("minimap").Style(style.Position(style.Absolute), style.Top(stripTop), style.Width(e.minimap.room), style.Height(stripH), style.Cursor(style.CursorPointer)).KeepFocus().FocusRing(false).Role(ui.RoleScroll).
		Label(i18n.T("文档小地图导航")).Tooltip(i18n.T("文档小地图"))
	if rightInset > 0 {
		strip.Style(style.Right(rightInset))
	} else {
		strip.Style(style.Right(0))
	}

	strip.OnScroll(func(ev ui.ScrollEvent) bool {

		if ev.Mods&(ui.Shift|ui.Cmd|ui.Ctrl) != 0 {
			return false
		}
		if math.Abs(float64(ev.DY)) < .01 || abs32(ev.DX) > abs32(ev.DY) {
			return false
		}
		maxScroll := e.outlineState.scrollMax
		next := min(max(0, e.Scroll.Y()+ev.DY), maxScroll)
		if next == e.Scroll.Y() {
			return false
		}
		e.scrollGlide.active = false
		e.outlineState.jump.id = ""
		e.reveal = false
		e.Scroll.SetY(next)
		e.updateAfter(0)
		return true
	})
	strip.OnPointer(func(ev ui.PointerEvent) {
		if ev.Button != 0 && ev.Kind != ui.PointerCancel {
			return
		}
		track, thumb := e.minimapGeometry()
		y := ev.Y
		switch ev.Kind {
		case ui.PointerPress:
			e.minimap.dragging = true
			e.minimap.grabFrac = .5
			if y >= thumb.Y && y <= thumb.Y+thumb.H && thumb.H > 0 {
				e.minimap.grabFrac = (y - thumb.Y) / thumb.H
			}
		case ui.PointerRelease, ui.PointerCancel:
			e.minimap.dragging = false
			strip.Repaint()
			return
		}
		if e.minimap.dragging {
			e.scrollFromMinimap(y, track, thumb.H)
			strip.Repaint()
		}
	})
	type minimapWatchKey struct {
		rev         uint64
		size        ui.Size
		thumbHalfPx int
	}
	ui.Watch(func() minimapWatchKey {
		rev := e.mount.revision.Get()
		size := pane.Size().Get()
		_ = e.Scroll.Track().Y()
		_, thumb := e.minimapGeometry()
		return minimapWatchKey{
			rev:         rev,
			size:        size,
			thumbHalfPx: int(math.Round(float64(thumb.Y) * 2)),
		}
	}, func(_, _ minimapWatchKey) {
		strip.Repaint()
	})
	strip.Draw(func(p *ui.Painter, r ui.Rect) {
		e.paintMinimap(p, r, theme, p.Hovered(), e.minimapProfile())
	})
}

func (e *Editor) paintMinimap(p *ui.Painter, r ui.Rect, t *ui.Theme, hovered bool, profile *minimapProfile) {
	track, thumb := e.minimapGeometry()
	if track.W <= 0 || track.H <= 0 {
		return
	}
	track.X += r.X
	track.Y += r.Y
	thumb.X += r.X
	thumb.Y += r.Y
	if hovered || e.minimap.dragging {
		p.Fill(r, t.Text.Alpha(.03), 8)
	}
	p.Fill(track, t.Text.Alpha(.025), 4)
	rowH := track.H / minimapRows
	ink := t.Text
	for i := range profile.rows {
		row := &profile.rows[i]
		if row.tone == minimapToneNone || row.x1 <= row.x0 {
			continue
		}
		y := track.Y + float32(i)*rowH
		if y >= track.Y+track.H {
			break
		}
		h := min(max(float32(1), rowH*row.tone.height()), track.Y+track.H-y)
		p.Fill(ui.Rect{
			X: track.X + row.x0*track.W,
			Y: y,
			W: (row.x1 - row.x0) * track.W,
			H: h,
		}, ink.Alpha(row.tone.alpha()), 0)
	}
	fill, rim := t.Accent.Alpha(.14), t.Accent.Alpha(.55)
	if hovered || e.minimap.dragging {
		fill, rim = t.Accent.Alpha(.20), t.Accent.Alpha(.75)
	}
	p.Fill(thumb, fill, 3)
	p.Border(thumb, rim, 1, 3)
}
