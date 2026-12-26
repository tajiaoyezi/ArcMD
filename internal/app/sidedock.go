package app

import (
	"math"
	"slices"
	"time"

	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/prefs"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The side panel, version control or what waits for the next sync, sits right
// of the document or below it and keeps a size for each place. One layer over
// the document's area holds its title row and its cards and places them itself
// (sideLayout). Going to the other place therefore carries every card there
// instead of making it again: the text being typed, the caret, the scroll
// positions and a push on its way stay as they are.

// The parts a sideLayout places. sideBlank takes the room of all cards while
// there is nothing to show in them.
const (
	sideTitle = iota
	sideBranch
	sideTimeline
	sideConflicts
	sideChanges
	sideSpaces
	sideFoot
	sideBlank
	sideParts
)

const (
	sideMargin   = float32(8)  // around the panel and between its cards
	sideDocGap   = float32(6)  // from the document to the cards beside it
	sideTitleLow = float32(34) // the title row below the document
	sideWide     = float32(900)

	// The document keeps this much. Beside a narrower one the panel goes
	// below, and comes back once there is room again.
	sideMinDoc    = float32(480)
	sideEnoughDoc = float32(520)
	sideMinDocH   = float32(220)
	// sideTightWidth is the panel's width beside a document that is too
	// narrow, where it only is when asked to.
	sideTightWidth = float32(308)
	// sideMinList is the least the timeline takes below the document. With
	// less it does not show, and the files have all the room.
	sideMinList = float32(240)

	sideOpenTime = 260 * time.Millisecond
	sideMoveTime = 320 * time.Millisecond
	// sideClockTime is the whole way to the other place: the title row
	// arrives after the cards.
	sideClockTime = 330 * time.Millisecond
	sideRiseTime  = 400 * time.Millisecond

	sideRight = "right"
)

// sideEase is how the panel and what is in it move.
var sideEase = ui.CubicBezier(.2, .8, .25, 1)

// sideDock is where the side panel is.
type sideDock struct {
	// width and height are the sizes chosen while it is dragged; 0 takes
	// the saved ones.
	width, height float32
	// tight says that the document has no room for the panel beside it.
	// here is a place chosen for as long as that stays as it is.
	tight bool
	here  string

	dragging           bool
	dragFrom, dragSize float32
	// resizing says that the document's size follows the panel's.
	resizing bool

	layout *sideLayout
	lists  map[string]sideList
}

// sideList is a list of the side panel and where it is scrolled to.
type sideList struct {
	list ui.Element
	at   *ui.ScrollState
}

// keepsPlace returns where a list of the side panel is scrolled to. One that is
// made in the place of another, as when the desktop turns dark, goes on there.
func (a *App) keepsPlace(key string, list ui.Element) *ui.ScrollState {
	key = a.state.ActiveSpace().ID + " " + key
	now := sideList{list, a.side.lists[key].at}
	if !a.side.lists[key].list.Valid() {
		now.at = ui.NewScrollState()
	}
	if a.side.lists == nil {
		a.side.lists = map[string]sideList{}
	}
	a.side.lists[key] = now
	list.TrackScroll(now.at)
	return now.at
}

// sideBelow reports whether the side panel belongs below the document.
func (a *App) sideBelow() bool {
	if a.side.here != "" {
		return a.side.here == prefs.PanelBottom
	}
	return a.side.tight || a.prefs != nil && a.prefs.PanelPlace == prefs.PanelBottom
}

// sideKind is what the side panel shows.
type sideKind uint8

const (
	sideNone sideKind = iota
	sideGit
	sideCloud
)

// sideAsked is the panel the user opened.
func (a *App) sideAsked() sideKind {
	switch {
	case a.gitPanel.open:
		return sideGit
	case a.cloud.open:
		return sideCloud
	}
	return sideNone
}

// sideShows is the panel that shows.
func (a *App) sideShows() sideKind {
	if a.state.ActiveSpace() == nil || a.focus || a.library.open || a.spaceForm.open && a.spaceForm.id == "" {
		return sideNone
	}
	return a.sideAsked()
}

// sideOpen reports whether the side panel shows.
func (a *App) sideOpen() bool { return a.sideShows() != sideNone }

func (a *App) closeSidePanel() {
	if a.gitPanel.open {
		a.closeGitPanel()
	}
	if a.cloud.open {
		a.closeCloudPanel()
	}
}

// leaveToSidePanel leaves what hides the side panel.
func (a *App) leaveToSidePanel() {
	if !a.focus && !a.library.open {
		return
	}
	a.focus = false
	a.clearLibraryState()
	a.moreMenuOpen = false
	a.peek = false
	a.peekLeave = time.Time{}
}

// sideBesideDoc reports whether the side panel takes the room right of the
// document, which the assistant and the comments also use.
func (a *App) sideBesideDoc() bool { return a.sideOpen() && !a.sideBelow() }

// sidebarRoom is the width the sidebar takes once it is at rest.
func (a *App) sidebarRoom() float32 {
	if a.library.open || a.folded() || a.focus {
		return 0
	}
	return a.sidebarPaneWidth()
}

func (a *App) savedSideWidth() float32 {
	if a.side.width > 0 {
		return a.side.width
	}
	return a.prefs.EffectiveGitPanelWidth()
}

func (a *App) savedSideHeight() float32 {
	if a.side.height > 0 {
		return a.side.height
	}
	return a.prefs.EffectiveGitPanelHeight()
}

// sideBounds returns the least and the most the panel measures in a window of
// this size: its height below the document, its width beside it.
func (a *App) sideBounds(below bool, win ui.Size) (lo, hi float32) {
	if below {
		lo, hi = prefs.MinGitPanelHeight, min(prefs.MaxGitPanelHeight, win.Height-46-sideMinDocH)
	} else {
		lo, hi = prefs.MinGitPanelWidth, min(prefs.MaxGitPanelWidth, win.Width-a.sidebarRoom()-sideMargin-sideDocGap-sideMinDoc)
	}
	return lo, max(lo, hi)
}

func (a *App) sideWidth(win ui.Size) float32 {
	if a.side.tight {
		return sideTightWidth
	}
	lo, hi := a.sideBounds(false, win)
	return min(hi, max(lo, a.savedSideWidth()))
}

func (a *App) sideHeight(win ui.Size) float32 {
	lo, hi := a.sideBounds(true, win)
	return min(hi, max(lo, a.savedSideHeight()))
}

// resizeSide gives the panel a size at its place, within what the window has
// room for. On a scaled screen that is not a whole number.
func (a *App) resizeSide(size float32, win ui.Size) {
	below := a.sideBelow()
	lo, hi := a.sideBounds(below, win)
	size = min(float32(math.Floor(float64(hi))), max(lo, float32(math.Round(float64(size)))))
	if below {
		a.side.height = size
	} else {
		a.side.width = size
	}
	a.modelChanged()
}

func (a *App) saveSideSize() {
	if a.prefs == nil {
		return
	}
	w, h := a.savedSideWidth(), a.savedSideHeight()
	if w == prefs.DefaultGitPanelWidth {
		w = 0
	}
	if h == prefs.DefaultGitPanelHeight {
		h = 0
	}
	if a.prefs.GitPanelWidth != w || a.prefs.GitPanelHeight != h {
		a.prefs.GitPanelWidth, a.prefs.GitPanelHeight = w, h
		a.savePrefs()
	}
}

// leaveSide ends what cannot go on when the panel does not show.
func (a *App) leaveSide() {
	a.endSideDrag()
	if !a.sideOpen() {
		a.gitPanel.question = nil
	}
}

// endSideDrag lets go of the edge of the panel where it is.
func (a *App) endSideDrag() {
	if a.side.dragging {
		a.side.dragging = false
		a.saveSideSize()
	}
}

// switchSidePlace moves the panel from beside the document to below it, or
// back, and opens it there. While the document is too narrow for the panel,
// the choice holds until it is not.
func (a *App) switchSidePlace() {
	below := !a.sideBelow()
	if a.side.tight {
		a.side.here = sideRight
		if below {
			a.side.here = prefs.PanelBottom
		}
	} else {
		a.side.here = ""
		if a.prefs != nil {
			a.prefs.PanelPlace = ""
			if below {
				a.prefs.PanelPlace = prefs.PanelBottom
			}
			a.savePrefs()
		}
	}
	switch {
	case a.sideOpen():
	case a.cloud.open || !a.gitPanel.open && a.gitSpace() == nil:
		a.openCloudPanel()
	default:
		a.openGitPanel()
	}
	a.makeRoomBeside()
	a.modelChanged()
}

// makeRoomBeside closes the assistant and the comments when the side panel
// takes their room.
func (a *App) makeRoomBeside() {
	if !a.sideBesideDoc() {
		return
	}
	a.qa.open = false
	if a.doc != nil {
		a.doc.commentsOpen = false
	}
}

// sideFree is the width the document has left with the panel beside it. It is
// 0 while neither shows.
func (a *App) sideFree(win ui.Size) float32 {
	if a.focus || a.library.open {
		return 0
	}
	return max(1, win.Width-a.sidebarRoom()-a.savedSideWidth()-sideMargin-sideDocGap)
}

// fitSide moves the panel below the document when free, the width it would
// leave the document beside it, is too little, and back once it is enough.
func (a *App) fitSide(free float32) {
	tight := a.side.tight
	if free == 0 {
		return
	}
	if !tight && a.side.here != "" && a.rightPanelKind() == rightPanelNone {
		a.side.here = "" // the assistant has left the room beside the document
		a.modelChanged()
	}
	if free < sideMinDoc {
		tight = true
	} else if free >= sideEnoughDoc {
		tight = false
	}
	if tight == a.side.tight {
		return
	}
	a.side.tight, a.side.here = tight, ""
	if a.sideBesideDoc() && a.rightPanelKind() != rightPanelNone {
		// The assistant came to the right while the panel was below.
		a.side.here = prefs.PanelBottom
	}
	a.modelChanged()
}

// sideFrame ties the side panel to the document's area while the window
// shows: how far it is open, and how far on its way to the other place.
type sideFrame struct {
	a *App
	c *ui.Context
	// base is the document's margin at its right without the panel, left the
	// one at its left, and area the width of the document's area.
	base, left, area func() float32

	open, fade  *ui.Animated
	clock, rise *ui.Animated
	// below is where the panel is, or goes to; was is where it was before,
	// and from what the document left at its right and below it then.
	below, was bool
	from       ui.Size
	kind       *ui.Signal[sideKind] // the panel that shows, or did last

	// grow is how far the panel is from old, the width and the height it
	// had, to the ones a key or a double click gave it.
	grow *ui.Animated
	old  ui.Size
}

func (a *App) newSideFrame(base, left, area func() float32) *sideFrame {
	c := ui.Current()
	f := &sideFrame{a: a, c: c, base: base, left: left, area: area, below: a.sideBelow()}
	shown := func() float32 { a.watchModel(); return b2f(a.sideOpen()) }
	f.open = ui.AnimateTo(shown, ui.Animation{Duration: sideOpenTime, Ease: sideEase})
	f.fade = ui.AnimateTo(shown, ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.EaseOut, NonMotion: true})
	f.clock = ui.NewAnimated(1, ui.Animation{Duration: sideClockTime, Ease: ui.Linear})
	f.rise = ui.NewAnimated(1, ui.Animation{Duration: sideRiseTime, Ease: ui.Linear})
	f.grow = ui.NewAnimated(1, ui.Animation{Duration: sideOpenTime, Ease: sideEase})
	type room struct {
		free  float32
		taken uint8
	}
	ui.Watch(func() room { a.watchModel(); return room{a.sideFree(c.Size().Get()), a.rightPanelKind()} }, func(now, _ room) { a.fitSide(now.free) })
	a.fitSide(ui.Untrack(func() float32 { return a.sideFree(c.Size().Get()) }))
	ui.Watch(func() bool { a.watchModel(); return a.sideBelow() }, func(below, _ bool) {
		if below == f.below {
			return
		}
		a.endSideDrag()
		if f.open.Peek() == 0 {
			f.below = below
			return
		}
		// It may turn round on its way.
		f.from.Width, f.from.Height = f.margins()
		f.below, f.was = below, f.below
		if a.side.layout != nil {
			a.side.layout.depart()
		}
		f.clock.Jump(0)
		f.clock.Set(1)
		a.makeRoomBeside()
	})
	f.kind = ui.NewSignal(ui.Untrack(a.sideShows))
	ui.Watch(func() sideKind { a.watchModel(); return a.sideShows() }, func(kind, _ sideKind) {
		if kind == sideNone {
			a.leaveSide()
			return
		}
		f.kind.Set(kind)
		f.rise.Jump(0)
		f.rise.Set(1)
	})
	// The assistant and the comments take the room beside the document from
	// the panel when they are asked for, also from the focus mode, where the
	// panel does not show. Those of a document opened now were asked for
	// before.
	type asked struct {
		qa, comments bool
		doc          *document
	}
	made := false
	ui.Watch(func() asked {
		a.watchModel()
		return asked{a.qa.open, a.doc != nil && a.doc.commentsOpen, a.doc}
	}, func(now, was asked) {
		if !made {
			made, was.doc = true, now.doc
		}
		switch {
		case !a.sideBesideDoc():
		case now.qa && !was.qa, now.comments && !was.comments && now.doc == was.doc:
			a.closeSidePanel()
		case now.comments && now.doc != was.doc:
			a.makeRoomBeside()
			a.modelChanged()
		}
	})
	ui.Watch(func() bool {
		a.watchModel()
		return a.side.dragging || !f.open.Settled() || !f.clock.Settled() || !f.grow.Settled()
	}, func(on, _ bool) { a.side.resizing = on; a.modelChanged() })
	ui.OnCleanup(func() {
		a.leaveSide()
		a.side.resizing = false
	})
	// Toasts show above the panel below the document, not over it. Their place
	// stays in the focus mode, which has no panel.
	ui.ToastViewport(func(v ui.Element) {
		v.Style(s.AlignSelf(s.Center), s.MarginTop(s.AutoMargin), s.MarginBottom(func() float32 {
			_, bottom := f.margins()
			if a.focus {
				bottom = sideMargin
			}
			return 16 + bottom - sideMargin
		}))
	})
	return f
}

// size returns the panel's width beside the document and its height below it.
func (f *sideFrame) size(win ui.Size) ui.Size {
	to := ui.Size{Width: f.a.sideWidth(win), Height: f.a.sideHeight(win)}
	if q := f.grow.Get(); q < 1 {
		to = ui.Size{Width: lerp(f.old.Width, to.Width, q), Height: lerp(f.old.Height, to.Height, q)}
	}
	return to
}

// glide has the panel go smoothly to the size that change gives it.
func (f *sideFrame) glide(change func()) {
	f.old = ui.Untrack(func() ui.Size { return f.size(f.c.Size().Get()) })
	change()
	f.grow.Jump(0)
	f.grow.Set(1)
}

// travel is how far the cards are on their way to where the panel belongs, 1
// once they are there.
func (f *sideFrame) travel() float32 {
	return sideCurve(f.clock.Get()*float32(sideClockTime)/float32(sideMoveTime), 0, 1)
}

// sideCurve eases t from a to b on the panel's curve.
func sideCurve(t, a, b float32) float32 { return sideEase(seg(t, a, b)) }

// margins returns what the document leaves at its right and below it.
func (f *sideFrame) margins() (right, bottom float32) {
	a := f.a
	a.watchModel()
	base, size := f.base(), f.size(f.c.Size().Get())
	right, bottom = size.Width+sideMargin+sideDocGap, sideMargin
	if f.below {
		right, bottom = base, size.Height
	}
	p := f.open.Get()
	right, bottom = lerp(base, right, p), lerp(sideMargin, bottom, p)
	if q := f.travel(); q < 1 {
		right, bottom = lerp(f.from.Width, right, q), lerp(f.from.Height, bottom, q)
	}
	return right, bottom
}

// width is the room of the cards below the document.
func (f *sideFrame) width() float32 { return f.area() - f.left() - f.base() }

// narrow reports whether the panel below the document has no room for its
// timeline.
func (f *sideFrame) narrow() bool {
	first, _ := sideColumns(f.width())
	return f.titleBelow() && first == 0
}

// titleBelow reports whether the title row is laid out for the place below
// the document. It changes over halfway, while it does not show.
func (f *sideFrame) titleBelow() bool {
	f.a.watchModel()
	below := f.a.sideBelow()
	if f.clock.Get()*float32(sideClockTime) < float32(90*time.Millisecond) {
		return f.was
	}
	return below
}

// titleMoves fades the title row out where it was and in where it goes.
func (f *sideFrame) titleMoves() s.Attr {
	at := func() (shown, y, blur float32) {
		ms := f.clock.Get() * float32(sideClockTime/time.Millisecond)
		if ms < 90 {
			q := sideCurve(ms, 0, 90)
			return 1 - q, 0, 3 * q
		}
		q := sideCurve(ms, 160, 330)
		if f.titleBelow() {
			y = 6
		}
		return q, y * (1 - q), 4 * (1 - q)
	}
	return s.Of(
		ui.LiveOpacity(func() float32 { shown, _, _ := at(); return shown }),
		ui.LivePose(func() s.Transform { _, y, _ := at(); return s.Transform{Y: y} }),
		s.Blur(func() float32 { _, _, blur := at(); return blur }),
	)
}

// sideGeometry is what a sideLayout places its parts by.
type sideGeometry struct {
	w, h, left, right float32
	bar               float32 // the title row's height beside the document
	below, titleBelow bool
	travel            float32
	grip              bool
}

func (f *sideFrame) geometry() sideGeometry {
	a := f.a
	a.watchModel()
	size := f.size(f.c.Size().Get())
	g := sideGeometry{
		w: size.Width, h: size.Height, left: f.left(), right: f.base(),
		bar: max(f.c.TitleBar().Get().Height, 46), below: a.sideBelow(), titleBelow: f.titleBelow(), travel: f.travel(),
	}
	g.grip = f.clock.Settled() && f.open.Get() == 1 && (g.below || !a.side.tight)
	return g
}

// clip hides what the panel does not show yet as it opens, or any more as it
// closes. On its way to the other place it shows whole.
func (f *sideFrame) clip() s.Inset {
	p := f.open.Get()
	if p == 1 || !f.clock.Settled() {
		return s.Inset{}
	}
	f.a.watchModel()
	win := f.c.Size().Get()
	size := f.size(win)
	if f.a.sideBelow() {
		return s.Inset{Top: max(.01, win.Height-lerp(sideMargin, size.Height, p)-sideDocGap)}
	}
	return s.Inset{Left: max(.01, f.area()-lerp(sideMargin, size.Width+sideMargin+sideDocGap, p)-sideDocGap)}
}

// rises gives an element the motion of the i-th part of a panel that opens.
func (f *sideFrame) rises(i int) s.Attr {
	at := func() float32 {
		ms := f.rise.Get() * float32(sideRiseTime/time.Millisecond)
		from := float32(40 + 45*i)
		return sideCurve(ms, from, from+170)
	}
	return s.Of(
		ui.LiveOpacity(at),
		ui.LivePose(func() s.Transform { return s.Transform{Y: 10 * (1 - at())} }),
		s.Blur(func() float32 { return 6 * (1 - at()) }),
	)
}

// settles fades in what a card holds after it left for the other place.
func (f *sideFrame) settles() s.Attr {
	at := func() float32 {
		return sideCurve(f.clock.Get()*float32(sideClockTime/time.Millisecond), 20, 210)
	}
	return s.Of(ui.LiveOpacity(at), s.Blur(func() float32 { return 3 * (1 - at()) }))
}

// sideSlot is a part's height on its way to what it needs.
type sideSlot struct {
	h, from, to float32
	start       time.Time
	time        time.Duration
	ease        time.Duration // how long the next change takes; 0 is at once
}

// sideLayout places the parts of the side panel in the document's area.
type sideLayout struct {
	f     *sideFrame
	layer ui.Element
	parts [sideParts]ui.Element
	lay   func(w, h float32) [sideParts]ui.Rect // where the cards go
	grip  ui.Element
	// footBtn is the button of the last line.
	footBtn ui.Element
	// ask is where a question about a button of the panel points to.
	ask   ui.Element
	askAt ui.Rect

	g     sideGeometry
	at    [sideParts]ui.Rect
	from  [sideParts]ui.Rect
	slots [sideParts]sideSlot
	loop  *ui.FrameLoop
}

// depart notes where every card is before the panel goes to the other place.
func (l *sideLayout) depart() { l.from = l.at }

// ease makes the next change of a card's height take d.
func (l *sideLayout) ease(part int, d time.Duration) {
	if l != nil {
		l.slots[part].ease = d
	}
}

func (l *sideLayout) ContentSize() (w, h float32) { return 0, 0 }

// need is the height a part's content takes at this width, up to most, on its
// way there from what it took before when ease said so.
func (l *sideLayout) need(part int, w, most float32) float32 {
	_, h := l.parts[part].MeasureWithin(w, 1e6)
	h = min(h, most)
	sl := &l.slots[part]
	now := l.f.c.Now()
	if h != sl.to {
		if sl.ease > 0 && sl.to > 0 && !l.f.a.reduceMotion {
			sl.from, sl.start, sl.time = sl.h, now, sl.ease
			l.loop.Start()
		}
		sl.to = h
	}
	sl.ease = 0
	sl.h = h
	if sl.time > 0 {
		if t := float32(now.Sub(sl.start)) / float32(sl.time); t < 1 {
			sl.h = lerp(sl.from, h, sideEase(t))
		} else {
			sl.time = 0
		}
	}
	return sl.h
}

// moving reports whether a card is on its way to another height. One that has
// no place any more is not measured again.
func (l *sideLayout) moving() bool {
	now := l.f.c.Now()
	return slices.ContainsFunc(l.slots[:], func(sl sideSlot) bool { return now.Sub(sl.start) < sl.time })
}

// room is where the cards go: beside the document, or below it.
func (l *sideLayout) room(w, h float32) ui.Rect {
	if l.g.below {
		y := h - l.g.h + sideMargin + sideTitleLow
		return ui.Rect{X: l.g.left, Y: y, W: w - l.g.right - l.g.left, H: h - sideMargin - y}
	}
	return ui.Rect{X: w - sideMargin - l.g.w, Y: l.g.bar, W: l.g.w, H: h - sideMargin - l.g.bar}
}

// gitCards places the cards of version control.
func (l *sideLayout) gitCards(w, h float32) (at [sideParts]ui.Rect) {
	switch r := l.room(w, h); {
	case !l.f.a.gitPanel.snap.IsRepo:
		at[sideBlank] = r
		return at
	case l.g.below:
		return l.gitUnder(r)
	default:
		return l.gitBeside(r)
	}
}

// gitBeside lays the cards out in a column: the last line stays at the
// bottom, and the timeline takes what the others leave.
func (l *sideLayout) gitBeside(r ui.Rect) (at [sideParts]ui.Rect) {
	x, y, end, h := r.X, r.Y, r.Y+r.H, r.H
	foot := l.need(sideFoot, l.g.w, h)
	at[sideFoot] = ui.Rect{X: x, Y: end - foot, W: l.g.w, H: foot}
	branch := l.need(sideBranch, l.g.w, h)
	at[sideBranch] = ui.Rect{X: x, Y: y, W: l.g.w, H: branch}
	y += branch + min(sideMargin, branch)
	room := end - foot - 2*sideMargin - y
	changes := l.need(sideChanges, l.g.w, max(46, room-120))
	timeline := l.need(sideTimeline, l.g.w, max(0, room-changes))
	at[sideTimeline] = ui.Rect{X: x, Y: y, W: l.g.w, H: timeline}
	at[sideChanges] = ui.Rect{X: x, Y: y + timeline + sideMargin, W: l.g.w, H: changes}
	return at
}

// sideColumns shares the width below the document between the timeline and
// the other cards.
func sideColumns(width float32) (first, second float32) {
	second = min(600, max(360, width*.52))
	if width <= sideWide {
		second = min(600, max(330, width*.48))
	}
	if first = width - second - sideMargin; first < sideMinList {
		return 0, width
	}
	return first, second
}

// gitUnder lays the cards out side by side: the timeline at the left, the
// files, the message and the last line at the right.
func (l *sideLayout) gitUnder(r ui.Rect) (at [sideParts]ui.Rect) {
	x, y, end, h := r.X, r.Y, r.Y+r.H, r.H
	first, second := sideColumns(r.W)
	if first > 0 {
		at[sideTimeline] = ui.Rect{X: x, Y: y, W: first, H: r.H}
		x += first + sideMargin
	}
	branch := l.need(sideBranch, second, h)
	at[sideBranch] = ui.Rect{X: x, Y: y, W: second, H: branch}
	y += branch + min(sideMargin, branch)
	foot, rest := l.need(sideFoot, second, h), end-y
	at[sideFoot] = ui.Rect{X: x, Y: end - foot, W: second, H: foot}
	at[sideChanges] = ui.Rect{X: x, Y: y, W: second, H: max(0, rest-foot-sideMargin)}
	// A low panel has no room for both while something is written in it. What
	// is left out lies below the window.
	out := end + 3*sideMargin
	if least := l.f.a.sideFilesRoom(); at[sideChanges].H < least {
		if l.f.a.gitFoot().tone == gitFootFailed && foot <= rest {
			// What went wrong and what to do about it always show.
			if at[sideChanges].H < 42 {
				at[sideChanges].Y = out
			}
		} else if rest >= least {
			at[sideChanges].H, at[sideFoot].Y = rest, out
		} else {
			at[sideChanges].Y = out
			if rest < foot {
				at[sideFoot].Y = out
			}
		}
	}
	return at
}

// sideFilesRoom is the least height at which the card with the files below
// the document is of use.
func (a *App) sideFilesRoom() float32 {
	switch p := &a.gitPanel; {
	case len(p.snap.Changes) == 0:
		return 42
	case p.noteOpen:
		return 142
	default:
		return 98
	}
}

// Place puts every part where it belongs, or on its way there.
func (l *sideLayout) Place(w, h float32) {
	at := l.lay(w, h)
	for i := range at {
		if from := l.from[i]; l.g.travel < 1 && from.W > 0 && at[i].W > 0 {
			at[i] = lerpRect(from, at[i], l.g.travel)
		}
	}
	at[sideTitle] = ui.Rect{X: w - sideMargin - l.g.w, W: l.g.w, H: l.g.bar}
	if l.g.titleBelow {
		at[sideTitle] = ui.Rect{X: l.g.left, Y: h - l.g.h + sideMargin, W: w - l.g.right - l.g.left, H: sideTitleLow}
	}
	l.at = at
	for i, r := range at {
		if l.parts[i].Valid() {
			l.parts[i].Place(r.X, r.Y, r.W, r.H)
		}
	}
	switch {
	case !l.g.grip:
		l.grip.Place(0, 0, 0, 0)
	case l.g.below:
		l.grip.Place(l.g.left, h-l.g.h, w-l.g.right-l.g.left, sideMargin)
	default:
		l.grip.Place(w-sideMargin-sideDocGap-l.g.w-1, l.g.bar, sideMargin, h-l.g.bar-sideMargin)
	}
	l.ask.Place(l.askAt.X, l.askAt.Y, l.askAt.W, l.askAt.H)
}

// within returns where in the layer r is, a place in the window. One below the
// panel's end has no room to be seen.
func (l *sideLayout) within(r ui.Rect) ui.Rect {
	in := l.layer.Bounds()
	return ui.Rect{X: r.X - in.X, Y: min(r.Y-in.Y, in.H-r.H), W: r.W, H: r.H}
}

// pointAt has the next question point to at, a place in the layer.
func (l *sideLayout) pointAt(at ui.Rect) {
	l.askAt = at
	l.layer.Relayout()
}

// sidePanel makes the panel over the document's area. It is made once for a
// space and lightness and stays while it moves or changes.
func (a *App) sidePanel(f *sideFrame) {
	type mounted struct {
		kind  sideKind
		space string
		dark  bool
	}
	ui.DynamicOn(func() mounted {
		a.watchModel()
		sp := a.state.ActiveSpace()
		if sp == nil || f.open.Get() == 0 {
			return mounted{}
		}
		return mounted{f.kind.Get(), sp.ID, a.paperDark}
	}, func(k mounted) {
		if k.space == "" {
			return
		}
		l := &sideLayout{f: f, g: ui.Untrack(f.geometry)}
		a.side.layout = l
		ui.OnCleanup(func() {
			if a.side.layout == l {
				a.side.layout = nil
			}
			a.endSideDrag() // who holds the edge does not hear that it goes
		})
		layer := ui.Box().Key("side-panel").Style(
			s.Position(s.Absolute), s.Insets(0),
			ui.LiveOpacity(f.fade), s.ClipInset(f.clip),
		).PassThrough(true)
		l.layer = layer
		l.loop = ui.OnFrame(func(ui.Frame) bool {
			layer.Relayout()
			return l.moving()
		})
		layer.Children(func() {
			if k.kind == sideCloud {
				a.cloudView(l, gitColors(k.dark))
			} else {
				a.gitView(l, gitColors(k.dark))
			}
			l.grip = a.sideGrip(f)
			l.ask = ui.Box().Key("side-ask").PassThrough(true)
			a.gitQuestionPopup(l)
		})
		layer.Placer(l)
		ui.Watch(f.geometry, func(g, _ sideGeometry) {
			l.g = g
			layer.Relayout()
		})
	})
}

// sideGrip is the edge between the document and the panel, which changes the
// panel's size.
func (a *App) sideGrip(f *sideFrame) ui.Element {
	c := f.c
	size := func() float32 {
		now := ui.Untrack(func() ui.Size { return f.size(c.Size().Get()) })
		if a.sideBelow() {
			return now.Height
		}
		return now.Width
	}
	below := func() bool { a.watchModel(); return a.sideBelow() }
	hovered := ui.NewSignal(false)
	grip := ui.Box().Key("side-grip")
	grip.Style(s.Align(s.Center), s.Justify(s.Center), s.Cursor(func() s.CursorShape {
		if below() {
			return s.CursorResizeNS
		}
		return s.CursorResizeEW
	})).Focusable().Role(ui.RoleSplitter).
		Label(i18n.T("调整面板大小")).Tooltip(i18n.T("拖动调整面板大小；双击恢复默认")).
		OnHover(func(in bool) { hovered.Set(in) })
	grip.OnPointer(func(ev ui.PointerEvent) {
		at := ev.Window.X
		if a.sideBelow() {
			at = ev.Window.Y
		}
		switch {
		case ev.Kind == ui.PointerPress && ev.Button == 0:
			if ev.Clicks == 2 {
				f.glide(func() {
					if a.sideBelow() {
						a.side.height = prefs.DefaultGitPanelHeight
					} else {
						a.side.width = prefs.DefaultGitPanelWidth
					}
				})
				a.saveSideSize()
				a.modelChanged()
				return
			}
			a.side.dragging, a.side.dragFrom, a.side.dragSize = true, at, size()
			f.grow.Jump(1)
			a.modelChanged()
		case !a.side.dragging:
		case ev.Kind == ui.PointerMove:
			a.resizeSide(a.side.dragSize+a.side.dragFrom-at, c.Size().Peek())
		case ev.Kind == ui.PointerCancel:
			a.side.dragging = false
			a.resizeSide(a.side.dragSize, c.Size().Peek())
		case ev.Kind == ui.PointerRelease:
			a.endSideDrag()
			a.modelChanged()
		}
	})
	step := func(key ui.Key, low bool, by float32) {
		grip.OnShortcut(0, key, func() {
			if a.sideBelow() == low {
				win := c.Size().Peek()
				from := a.sideWidth(win)
				if low {
					from = a.sideHeight(win)
				}
				f.glide(func() { a.resizeSide(from+by, win) })
				a.saveSideSize()
			}
		})
	}
	step(ui.KeyLeft, false, 16)
	step(ui.KeyRight, false, -16)
	step(ui.KeyUp, true, 16)
	step(ui.KeyDown, true, -16)
	bar := func(low bool) func() float32 {
		return func() float32 {
			if below() == low {
				return 44
			}
			return 3
		}
	}
	grip.Children(func() {
		ui.Box().Style(
			s.Width(bar(true)), s.Height(bar(false)), s.Radius(1.5), s.NoShrink(true),
			s.Background(a.accentNow),
			s.Opacity(func() float32 {
				a.watchModel()
				if a.side.dragging || hovered.Get() || grip.FocusVisible() {
					return .65
				}
				return 0
			}),
			ui.Animate(&ui.Transition{Opacity: true, Animation: ui.Animation{Duration: 120 * time.Millisecond}}),
		).IgnoreInput(true)
	})
	return grip
}
